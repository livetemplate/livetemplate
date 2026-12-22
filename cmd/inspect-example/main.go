// Command inspect-example runs the to-do app of inspect/exampleapp, and the
// inspect page at /inspect/.
//
// Do not serve it to a public network: the API of the page has no
// authentication.
package main

import (
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"runtime/debug"
	"strings"
	"time"

	"github.com/livetemplate/livetemplate"
	"github.com/livetemplate/livetemplate/inspect"
	"github.com/livetemplate/livetemplate/inspect/exampleapp"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8091", "address to listen on")
	bundle := flag.String("client-bundle", "", "file of the browser client (default: the pinned client from the CDN)")
	clientCommit := flag.String("client-commit", "", "commit of the client, for the page")
	statusFile := flag.String("status-file", "", "file whose first line the page shows, such as \"behind: <commit>\"")
	host := flag.String("host", "", "host names that can open the page, with commas between them (localhost and an IP address always can)")
	flag.Parse()
	if err := run(*addr, *host, *bundle, *clientCommit, *statusFile); err != nil {
		log.Fatal(err)
	}
}

func run(addr, host, bundle, clientCommit, statusFile string) error {
	var client []byte
	if bundle != "" {
		var err error
		if client, err = os.ReadFile(bundle); err != nil {
			return err
		}
	}
	saved, err := exampleapp.Saved()
	if err != nil {
		return err
	}
	rec := inspect.NewRecorder(inspect.Info{
		Catalogue:    saved["example"].Catalogue,
		CoreCommit:   coreCommit(),
		ClientCommit: clientCommit,
		Hosts:        strings.Split(host, ","),
	}, func() string { return firstLine(statusFile) })
	for name, s := range saved {
		rec.Save(name, s)
	}
	app, err := exampleapp.Handler(&exampleapp.Controller{}, client, livetemplate.WithInspect(rec))
	if err != nil {
		return err
	}
	mux := http.NewServeMux()
	mux.Handle("/inspect/", http.StripPrefix("/inspect", rec))
	mux.Handle("/", app)

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	fmt.Printf("app:     http://%s/\ninspect: http://%s/inspect/\n", ln.Addr(), ln.Addr())
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	return srv.Serve(ln)
}

// coreCommit is the commit that go build puts into the binary. go run puts
// none.
func coreCommit() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	commit, changed := "", ""
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			commit = s.Value
		case "vcs.modified":
			if s.Value == "true" {
				changed = " with local changes"
			}
		}
	}
	if commit == "" {
		return ""
	}
	return commit + changed
}

// firstLine reads the status file each time, because the update script can
// write it while the app runs.
func firstLine(file string) string {
	if file == "" {
		return ""
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return "no status: " + err.Error()
	}
	line, _, _ := strings.Cut(string(b), "\n")
	return strings.TrimSpace(line)
}
