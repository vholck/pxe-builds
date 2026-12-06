package main

import (
	"embed"
	"encoding/json"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

//go:embed templates/*.html static/style.css
var assets embed.FS

type page struct {
	Title    string
	Nav      string
	Instance InstanceView
	BarText  string
	Now      time.Time
	Data     any
	Error    string
}

func relAge(d time.Duration) string {
	switch {
	case d < 0:
		return "just now"
	case d < time.Minute:
		return strconv.Itoa(int(d.Seconds())) + " s ago"
	case d < time.Hour:
		return strconv.Itoa(int(d.Minutes())) + " min ago"
	case d < 48*time.Hour:
		return strconv.Itoa(int(d.Hours())) + " h ago"
	}
	return strconv.Itoa(int(d.Hours()/24)) + " days ago"
}

func humanBytes(n any) string {
	var v float64
	switch x := n.(type) {
	case int64:
		v = float64(x)
	case uint64:
		v = float64(x)
	case *int64:
		if x == nil {
			return "–"
		}
		v = float64(*x)
	default:
		return fmt.Sprint(n)
	}
	units := []string{"B", "KB", "MB", "GB", "TB"}
	i := 0
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%.0f %s", v, units[i])
	}
	return fmt.Sprintf("%.1f %s", v, units[i])
}

// textColour: black or white, whichever reads better on the bar colour.
func textColour(c string) string {
	if strings.HasPrefix(c, "#") {
		h := c[1:]
		if len(h) == 3 {
			h = string([]byte{h[0], h[0], h[1], h[1], h[2], h[2]})
		}
		if v, err := strconv.ParseUint(h, 16, 32); err == nil {
			r, g, b := float64(v>>16&0xff), float64(v>>8&0xff), float64(v&0xff)
			if 0.299*r+0.587*g+0.114*b > 150 {
				return "#000"
			}
		}
	}
	return "#fff"
}

func (a *App) templates() map[string]*template.Template {
	funcs := template.FuncMap{
		"ts": func(t time.Time) string {
			if t.IsZero() {
				return "–"
			}
			return t.UTC().Format("2006-01-02 15:04:05") + " UTC"
		},
		"short": func(t time.Time) string {
			if t.IsZero() {
				return "–"
			}
			return t.UTC().Format("01-02 15:04")
		},
		"age": func(t time.Time) string { return ageText(t, a.now()) },
		"clock": func(t time.Time) string {
			return t.UTC().Format("15:04:05")
		},
		"offset": func(t, start time.Time) string {
			return "+" + strconv.FormatFloat(t.Sub(start).Seconds(), 'f', 1, 64) + " s"
		},
		"bytes": humanBytes,
		"join":  strings.Join,
		"esc":   url.PathEscape,
		"refs":  func(rs []MachineRef) []MachineRef { return rs },
		"name": func(n, mac string) string {
			if n == "" {
				return "unnamed"
			}
			return n
		},
		"textcolour": textColour,
		"weburl":     webURL,
		"commiturl":  commitURL,
		"commit12":   shortCommit,
		"models":     modelNames,
		"stagename":  func(i int) string { return stageNames[i] },
		"deref": func(s *string) string {
			if s == nil {
				return ""
			}
			return *s
		},
	}
	base := template.Must(template.New("layout").Funcs(funcs).ParseFS(assets, "templates/layout.html"))
	out := map[string]*template.Template{}
	for _, p := range []string{"machines", "machine", "roots", "disks", "deployed", "message"} {
		t := template.Must(base.Clone())
		template.Must(t.ParseFS(assets, "templates/"+p+".html"))
		out[p] = t
	}
	return out
}

func (a *App) handler() http.Handler {
	tpl := a.templates()
	css, _ := assets.ReadFile("static/style.css")
	mux := http.NewServeMux()

	render := func(w http.ResponseWriter, name, title, nav string, data any, status int) {
		inst := a.instanceView()
		p := page{Title: title, Nav: nav, Instance: inst, Now: a.now(), Data: data}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(status)
		if err := tpl[name].ExecuteTemplate(w, "layout", p); err != nil {
			log.Printf("[ui] template %s: %v", name, err)
		}
	}
	api := func(w http.ResponseWriter, data any, status int) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(status)
		enc := json.NewEncoder(w)
		enc.SetIndent("", " ")
		_ = enc.Encode(Envelope{Instance: a.cfg.Instance, Generated: a.now(), Data: data})
	}
	apiErr := func(w http.ResponseWriter, status int, msg string) {
		api(w, map[string]string{"error": msg}, status)
	}

	mux.HandleFunc("GET /static/style.css", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		w.Header().Set("Cache-Control", "max-age=300")
		_, _ = w.Write(css)
	})
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		api(w, map[string]string{"status": "ok"}, http.StatusOK)
	})

	// API
	mux.HandleFunc("GET /api/v1/instance", func(w http.ResponseWriter, r *http.Request) { api(w, a.instanceView(), 200) })
	mux.HandleFunc("GET /api/v1/machines", func(w http.ResponseWriter, r *http.Request) { api(w, a.machinesView(), 200) })
	mux.HandleFunc("GET /api/v1/machines/{mac}", func(w http.ResponseWriter, r *http.Request) {
		mac, ok := validMAC(r.PathValue("mac"))
		if !ok {
			apiErr(w, 400, "not a MAC address")
			return
		}
		d, ok := a.machineDetail(mac, r.URL.Query().Get("preview") != "0")
		if !ok {
			apiErr(w, 404, "this instance has not seen "+mac)
			return
		}
		api(w, d, 200)
	})
	mux.HandleFunc("GET /api/v1/roots", func(w http.ResponseWriter, r *http.Request) { api(w, a.rootsView(), 200) })
	mux.HandleFunc("GET /api/v1/disks", func(w http.ResponseWriter, r *http.Request) { api(w, a.disksView(), 200) })
	mux.HandleFunc("GET /api/v1/deployed", func(w http.ResponseWriter, r *http.Request) { api(w, a.deployedView(), 200) })
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) { apiErr(w, 404, "no such API route") })

	// The boot menu, for iPXE (and for a person: the reasons are comments in it).
	mux.HandleFunc("GET /menu.ipxe", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		if !a.cfg.Menu {
			http.Error(w, "the boot menu of instance "+a.cfg.Instance+" is off (UI_MENU=0)", http.StatusNotFound)
			return
		}
		q := r.URL.Query()
		mac := ""
		if v := q.Get("mac"); v != "" {
			var ok bool
			if mac, ok = validMAC(v); !ok {
				http.Error(w, "mac is not a MAC address", http.StatusBadRequest)
				return
			}
		}
		var m *Machine
		if mac != "" {
			m = a.machineCopy(mac)
		}
		mb := loadMatchbox(a.cfg.Paths.Matchbox)
		a.eng.mu.RLock()
		chain := a.eng.DefaultChain
		a.eng.mu.RUnlock()
		v := a.menuView(m, mac, q, &mb)
		script := menuScript(v, a.cfg.Instance, a.version, chain, a.now())
		if !v.any() {
			// no entry, no menu: the chain fails and boot.ipxe runs the default
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(menuNone(v, script)))
			return
		}
		_, _ = w.Write([]byte(script))
	})

	// Pages
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		render(w, "machines", "Machines", "machines", a.machinesView(), 200)
	})
	mux.HandleFunc("GET /machines/{mac}", func(w http.ResponseWriter, r *http.Request) {
		mac, ok := validMAC(r.PathValue("mac"))
		if !ok {
			render(w, "message", "Not found", "", "Not a MAC address.", 404)
			return
		}
		d, ok := a.machineDetail(mac, true)
		if !ok {
			render(w, "message", "Not found", "", "This instance has not seen "+mac+".", 404)
			return
		}
		title := d.Name
		if title == "" {
			title = mac
		}
		render(w, "machine", title, "machines", d, 200)
	})
	// The one write: a machine's name and note, into the ui's own data.
	mux.HandleFunc("POST /machines/{mac}/name", func(w http.ResponseWriter, r *http.Request) {
		mac, ok := validMAC(r.PathValue("mac"))
		if !ok {
			http.Error(w, "not a MAC address", 400)
			return
		}
		if !sameOrigin(r) {
			http.Error(w, "form posted from another site", 403)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad form", 400)
			return
		}
		name := strings.TrimSpace(r.PostForm.Get("name"))
		note := strings.TrimSpace(r.PostForm.Get("note"))
		if utf8.RuneCountInString(name) > 64 || utf8.RuneCountInString(note) > 500 || !utf8.ValidString(name+note) {
			http.Error(w, "name up to 64 characters, note up to 500", 400)
			return
		}
		if err := a.setName(mac, name, note); err != nil {
			log.Printf("[ui] saving the name of %s: %v", mac, err)
			http.Error(w, "could not save: "+err.Error(), 500)
			return
		}
		log.Printf("[ui] %s named %q by %s", mac, name, r.RemoteAddr)
		http.Redirect(w, r, "/machines/"+mac+"?saved=1", http.StatusSeeOther)
	})
	mux.HandleFunc("GET /roots", func(w http.ResponseWriter, r *http.Request) {
		render(w, "roots", "Roots", "roots", a.rootsView(), 200)
	})
	mux.HandleFunc("GET /disks", func(w http.ResponseWriter, r *http.Request) {
		render(w, "disks", "Disks", "disks", a.disksView(), 200)
	})
	mux.HandleFunc("GET /deployed", func(w http.ResponseWriter, r *http.Request) {
		render(w, "deployed", "Deployed", "deployed", a.deployedView(), 200)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		render(w, "message", "Not found", "", "No such page.", 404)
	})

	return a.filter(mux)
}

// filter refuses clients outside UI_CLIENTS.
func (a *App) filter(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !clientAllowed(a.cfg.Clients, r.RemoteAddr) {
			http.Error(w, "this address may not use the ui of instance "+a.cfg.Instance+" (UI_CLIENTS)", http.StatusForbidden)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

// sameOrigin: a browser sends Origin with a form POST; it must be this
// host. Clients without Origin (curl, scripts) pass.
func sameOrigin(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if o == "" || o == "null" {
		return o == ""
	}
	u, err := url.Parse(o)
	return err == nil && u.Host == r.Host
}

func (a *App) setName(mac, name, note string) error {
	a.eng.mu.Lock()
	m := a.eng.machine(mac, time.Time{}) // naming a machine before it boots is allowed
	m.Name, m.Note, m.NamedAt = name, note, a.now()
	saved := a.machinesFile()
	a.eng.mu.Unlock()
	return a.store.Save(machinesFileName, saved)
}
