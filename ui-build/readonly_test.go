package main

import (
	"crypto/sha256"
	"encoding/hex"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The ui must never write to the deployment's data: the TFTP root, Matchbox,
// NFS and iSCSI data and the logs are only read. Two checks:
//
//  1. static: no call that creates, changes or removes a file appears in
//     the program's code outside internal/store (which writes only into the
//     ui's data directory);
//  2. at run time: reading a whole deployment, serving every page and API
//     route and saving a name leaves every file outside the data directory
//     as it was, and adds none.

var writeCalls = map[string]map[string]bool{
	"os": {"Create": true, "CreateTemp": true, "WriteFile": true, "OpenFile": true, "Mkdir": true,
		"MkdirAll": true, "MkdirTemp": true, "Rename": true, "Remove": true, "RemoveAll": true,
		"Chmod": true, "Chown": true, "Lchown": true, "Chtimes": true, "Truncate": true,
		"Symlink": true, "Link": true, "NewFile": true},
	"ioutil":  {"WriteFile": true, "TempFile": true, "TempDir": true},
	"syscall": {"Open": true, "Openat": true, "Creat": true, "Unlink": true, "Unlinkat": true, "Rename": true, "Renameat": true, "Mkdir": true, "Rmdir": true, "Truncate": true, "Ftruncate": true, "Chmod": true, "Chown": true, "Write": true, "Pwrite": true, "Link": true, "Symlink": true},
	"unix":    {"Open": true, "Openat": true, "Unlink": true, "Rename": true, "Write": true},
}

func TestNoWriteCallsOutsideStore(t *testing.T) {
	fset := token.NewFileSet()
	var found []string
	err := filepath.WalkDir(".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if filepath.ToSlash(p) == "internal/store" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, p, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			pkg, ok := sel.X.(*ast.Ident)
			if ok && writeCalls[pkg.Name][sel.Sel.Name] {
				found = append(found, fset.Position(sel.Pos()).String()+": "+pkg.Name+"."+sel.Sel.Name)
			}
			// file methods that write
			if sel.Sel.Name == "WriteString" || sel.Sel.Name == "WriteAt" || sel.Sel.Name == "Truncate" {
				if id, ok := sel.X.(*ast.Ident); ok && id.Obj != nil {
					found = append(found, fset.Position(sel.Pos()).String()+": ."+sel.Sel.Name+" on "+id.Name)
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(found) > 0 {
		t.Fatalf("write calls outside internal/store:\n%s", strings.Join(found, "\n"))
	}
}

type fileSig struct {
	mode os.FileMode
	size int64
	mt   int64
	sum  string
}

func treeSig(t *testing.T, root, skip string) map[string]fileSig {
	t.Helper()
	out := map[string]fileSig{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == skip {
			return filepath.SkipDir
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		s := fileSig{mode: fi.Mode(), size: fi.Size(), mt: fi.ModTime().UnixNano()}
		if fi.Mode().IsRegular() {
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			h := sha256.Sum256(b)
			s.sum = hex.EncodeToString(h[:])
		}
		out[p] = s
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestRunLeavesDeploymentUntouched(t *testing.T) {
	d, a := fullDeployment(t)
	before := treeSig(t, d.root, d.paths.Data)
	p := newPoller(a)
	d.appendTo(t, "log/dnsmasq.log", fileLog("Dec  3 20:40:00 dnsmasq-tftp[1]: sent @ipxe/boot.ipxe to "+ipPi4))
	before = treeSig(t, d.root, d.paths.Data)
	p.once(true)
	a.cfg.Menu = true
	h := a.handler()
	for _, path := range []string{"/", "/roots", "/disks", "/deployed", "/healthz", "/machines/" + macPi4, "/machines/" + macUEFI,
		"/api/v1/instance", "/api/v1/machines", "/api/v1/machines/" + macPi4, "/api/v1/roots", "/api/v1/disks", "/api/v1/deployed", "/menu.ipxe?mac=" + macPi4 + "&arch=arm64", "/nothing"} {
		do(t, h, "GET", path, lanClient, nil, nil)
	}
	do(t, h, "POST", "/machines/"+macPi5+"/name", lanClient, strings.NewReader(url.Values{"name": {"pi5"}}.Encode()),
		map[string]string{"Content-Type": "application/x-www-form-urlencoded"})
	p.once(true)
	after := treeSig(t, d.root, d.paths.Data)
	if len(before) != len(after) {
		t.Errorf("files outside the data directory: %d before, %d after", len(before), len(after))
	}
	for k, v := range before {
		if after[k] != v {
			t.Errorf("%s changed: %+v -> %+v", k, v, after[k])
		}
	}
	for k := range after {
		if _, ok := before[k]; !ok {
			t.Errorf("%s was created", k)
		}
	}
	if _, err := os.Stat(filepath.Join(d.paths.Data, machinesFileName)); err != nil {
		t.Errorf("the data directory was not written: %v", err)
	}
}
