package main

import (
	"net/url"
	"strings"
	"time"
)

// The Matchbox log (logrus text format), as the deployment copies it:
//
//	time="2026-12-03T22:39:27Z" level=info msg="HTTP GET /ipxe?mac=02-00-00-00-00-01&uuid=...&arch=arm64"
//	time="2026-12-03T22:39:27Z" level=info msg="No matching profile" labels="map[arch:arm64 mac:02:00:00:00:00:01 ...]"
//
// Matchbox logs every HTTP request. For /ipxe it adds "No matching profile"
// when no group (or no profile) matched; on a match it logs nothing more, so
// a request not followed by that line counts as answered with a profile.

// MatchboxEvent is one request to Matchbox.
type MatchboxEvent struct {
	T       time.Time
	Path    string            // "/ipxe", "/ignition", "/assets/...", ...
	Labels  map[string]string // query parameters; "mac" normalised to aa:bb:...
	MAC     string
	Matched bool // /ipxe only: no "No matching profile" followed
}

// logfmt splits key=value pairs; values may be quoted with \" escapes.
func logfmt(line string) map[string]string {
	out := map[string]string{}
	i := 0
	for i < len(line) {
		for i < len(line) && line[i] == ' ' {
			i++
		}
		j := i
		for j < len(line) && line[j] != '=' && line[j] != ' ' {
			j++
		}
		key := line[i:j]
		if j >= len(line) || line[j] != '=' {
			i = j + 1
			continue
		}
		j++
		var val strings.Builder
		if j < len(line) && line[j] == '"' {
			j++
			for j < len(line) && line[j] != '"' {
				if line[j] == '\\' && j+1 < len(line) {
					j++
				}
				val.WriteByte(line[j])
				j++
			}
			j++
		} else {
			for j < len(line) && line[j] != ' ' {
				val.WriteByte(line[j])
				j++
			}
		}
		if key != "" {
			out[key] = val.String()
		}
		i = j
	}
	return out
}

// matchboxParser keeps the last /ipxe request until the next line tells
// whether it matched.
type matchboxParser struct {
	pending *MatchboxEvent
}

// line feeds one log line and returns finished events.
func (p *matchboxParser) line(s string) []MatchboxEvent {
	kv := logfmt(s)
	t, err := time.Parse(time.RFC3339, kv["time"])
	if err != nil {
		return nil
	}
	t = t.UTC()
	msg := kv["msg"]
	var out []MatchboxEvent
	if msg == "No matching profile" {
		if p.pending != nil {
			ev := *p.pending
			ev.Matched = false
			p.pending = nil
			out = append(out, ev)
		}
		return out
	}
	if p.pending != nil {
		ev := *p.pending
		ev.Matched = true
		p.pending = nil
		out = append(out, ev)
	}
	if !strings.HasPrefix(msg, "HTTP GET ") {
		return out
	}
	u, err := url.Parse(strings.TrimPrefix(msg, "HTTP GET "))
	if err != nil {
		return out
	}
	ev := MatchboxEvent{T: t, Path: u.Path, Labels: map[string]string{}}
	q := u.Query()
	if q.Get("ui_preview") != "" {
		// this ui's own preview request (see preview.go)
		return out
	}
	for k := range q {
		v := q.Get(k)
		if strings.EqualFold(k, "mac") {
			if m := normMAC(v); m != "" {
				ev.Labels[k] = m
				ev.MAC = m
			}
			continue
		}
		ev.Labels[k] = v
	}
	if ev.MAC == "" {
		// a boot menu entry sends the MAC as hwaddr, so that the machine's
		// own group (selector mac) does not answer it
		ev.MAC = normMAC(q.Get("hwaddr"))
	}
	if ev.Path == "/ipxe" {
		p.pending = &ev
		return out
	}
	return append(out, ev)
}

// flush ends a pending request when no line has followed for idle (a match:
// nothing more is logged). idle < 0 ends it at once.
func (p *matchboxParser) flush(now time.Time, idle time.Duration) []MatchboxEvent {
	if p.pending == nil || (idle >= 0 && now.Sub(p.pending.T) < idle) {
		return nil
	}
	ev := *p.pending
	ev.Matched = true
	p.pending = nil
	return []MatchboxEvent{ev}
}
