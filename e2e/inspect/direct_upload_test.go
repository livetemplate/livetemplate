package inspect

import (
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/chromedp/chromedp"
	"github.com/redis/go-redis/v9"

	lt "github.com/livetemplate/livetemplate"
	"github.com/livetemplate/livetemplate/pubsub"
)

type directState struct {
	Got string `lvt:"persist"`
}

type directCtrl struct{ server string }

func (c directCtrl) UploadDocComplete(s directState, ctx *lt.Context) (directState, error) {
	for _, e := range ctx.GetCompletedUploads("doc") {
		s.Got += fmt.Sprintf("[%s %s %d %s on %s]", e.ClientName, e.ClientType, e.ClientSize, e.ExternalRef, c.server)
	}
	return s, nil
}

func (c directCtrl) Presign(e *lt.UploadEntry) (lt.UploadMeta, error) {
	return lt.UploadMeta{Uploader: "s3", URL: "/storage/" + e.ClientName + "?sig=1&by=" + c.server}, nil
}

const directPage = `<!DOCTYPE html><html><head><title>D</title></head><body>
<p>{{.Got}}</p><i>{{.lvt.UploadError "doc"}}</i><input type="file" lvt-upload="doc">
<script>window.events=[];for(const t of ["complete","error"])document.addEventListener("lvt:upload:"+t,e=>events.push(t+" "+(e.detail.error||"")),true)
window.sockets=[];window.WebSocket=class extends WebSocket{constructor(...a){super(...a);sockets.push(this)}}</script>
<script src="/client.js"></script></body></html>`

const directEnv = "LVT_DIRECT_SERVER" // name, address of Redis or "", "ws" or "http"

// TestDirectServer is no test. TestDirectUploadInChrome starts it as a server in a process of
// its own, because the handlers of one process share their secret.
func TestDirectServer(t *testing.T) {
	config := strings.Split(os.Getenv(directEnv), ",")
	if len(config) != 3 {
		return
	}
	c := directCtrl{config[0]}
	opts := []lt.Option{
		lt.WithParseText(directPage), lt.WithPermissiveOriginCheck(),
		lt.WithUpload("doc", lt.UploadConfig{Mode: lt.UploadModeDirect, External: c, AutoUpload: true, MaxFileSize: 1000}),
	}
	if config[1] != "" {
		client := redis.NewClient(&redis.Options{Addr: config[1]})
		opts = append(opts, lt.WithPubSubBroadcaster(pubsub.NewRedisBroadcaster(client)), lt.WithSessionStore(lt.NewRedisSessionStore(client)))
	}
	if config[2] == "http" {
		opts = append(opts, lt.WithWebSocketDisabled())
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(os.Stderr, "listens on %s\n", ln.Addr())
	go func() { _, _ = io.Copy(io.Discard, os.Stdin); os.Exit(0) }() // the test is over
	t.Fatal(http.Serve(ln, lt.Must(lt.New("direct", opts...)).Handle(c, lt.AsState(&directState{}))))
}

// startDirectServer returns the address of a new server and its log.
func startDirectServer(t *testing.T, name, redis, transport string) (*httputil.ReverseProxy, *syncBuffer) {
	t.Helper()
	cmd, log := exec.Command(os.Args[0], "-test.run=^TestDirectServer$"), &syncBuffer{}
	cmd.Env = append(os.Environ(), directEnv+"="+strings.Join([]string{name, redis, transport}, ","))
	cmd.Stdout, cmd.Stderr = log, log
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stdin.Close(); _ = cmd.Wait() })
	address := regexp.MustCompile(`listens on (\S+)`)
	for range 200 {
		if m := address.FindStringSubmatch(log.String()); m != nil {
			return httputil.NewSingleHostReverseProxy(&url.URL{Scheme: "http", Host: m[1]}), log
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("the server %s did not start:\n%s", name, log)
	return nil, nil
}

// TestDirectUploadInChrome: the browser sends a file to the storage, and the action gets it on
// each way: over the WebSocket, without one, after the connection of the start is gone, and on
// a second server with the same Redis.
func TestDirectUploadInChrome(t *testing.T) {
	bundle := clientBundle(t)
	var logs []*syncBuffer
	ctx, _ := startTab(t, func() string {
		var all strings.Builder
		for _, log := range logs {
			all.WriteString(log.String() + "\n---\n")
		}
		return all.String()
	})
	for _, c := range []struct {
		name, transport string
		redis           bool
		during          string // what the page does while the storage gets the file
		ends            string // the requests for the upload, and their servers
		action          string // the server that runs the action, or "" if core refuses the file
	}{
		{"over the WebSocket", "ws", true, "", "", "A"},
		{"without a WebSocket", "http", true, "", "start A, complete B", "B"},
		{"without a shared secret", "http", false, "", "start A, complete B", ""},
		{"the connection broke", "ws", true, "sockets.at(-1).close()", "complete B", "B"},
		{"the page has a new connection", "ws", true, "sockets.at(-1).close();void liveTemplateClient.performVisibilityReconnect()", "complete B", "B"},
	} {
		t.Run(c.name, func(t *testing.T) {
			address := ""
			if c.redis {
				address = miniredis.RunT(t).Addr()
			}
			first, log := startDirectServer(t, "A", address, c.transport)
			second, log2 := startDirectServer(t, "B", address, c.transport)
			logs = []*syncBuffer{log, log2}

			var mu sync.Mutex
			var uploads []string
			stored, goOn := make(chan string, 1), make(chan struct{})
			mux := http.NewServeMux()
			serveClient(mux, bundle)
			mux.HandleFunc("PUT /storage/", func(_ http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				stored <- r.RequestURI + " " + string(body)
				<-goOn
			})
			mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
				to, name := first, "A"
				phase := r.Header.Get("X-Lvt-Upload")
				if phase == "complete" {
					to, name = second, "B"
				}
				if phase != "" {
					mu.Lock()
					uploads = append(uploads, phase+" "+name)
					mu.Unlock()
				}
				to.ServeHTTP(w, r)
			})
			page := serve(t, mux)
			if err := chromedp.Run(ctx, chromedp.Navigate(page), chromedp.WaitVisible("input")); err != nil {
				t.Fatal(err)
			}
			waitFor(t, ctx, "the client", `!!window.liveTemplateClient&&liveTemplateClient.isReady()`)
			if got := eval[int](t, ctx, `sockets.length`) > 0; got != (c.transport == "ws") {
				t.Fatalf("the page has a WebSocket: %v", got)
			}
			eval[int](t, ctx, `{const d=new DataTransfer();d.items.add(new File(["hello"],"a b.txt",{type:"text/plain"}));const i=document.querySelector("input");i.files=d.files;i.dispatchEvent(new Event("change",{bubbles:true}))};0`)
			select {
			case got := <-stored:
				if got != "/storage/a%20b.txt?sig=1&by=A hello" {
					t.Fatalf("the storage got %q", got)
				}
			case <-time.After(20 * time.Second):
				t.Fatal("the storage got no file")
			}
			if c.during != "" {
				eval[int](t, ctx, c.during+`;0`)
				open := strings.Contains(c.during, "Reconnect")
				waitFor(t, ctx, "the state of the connection", fmt.Sprintf(`sockets[0].readyState===3&&(sockets.length>1&&sockets.at(-1).readyState===1)===%v`, open))
			}
			close(goOn)

			waitFor(t, ctx, "the end of the upload", `events.length>0`)
			events, shown := eval[string](t, ctx, `events.join()`), `document.querySelector("p").textContent`
			if c.action == "" {
				waitFor(t, ctx, "the error", `document.querySelector("i").textContent.includes("upload the file again")`)
				if got := eval[string](t, ctx, shown); got != "" || !strings.HasPrefix(events, "error the upload is not known") {
					t.Errorf("the page shows %q after the events %q", got, events)
				}
			} else {
				waitFor(t, ctx, "the file", shown+`!==""`)
				want := "[a b.txt text/plain 5 /storage/a b.txt?sig=1&by=A on " + c.action + "]"
				if got := eval[string](t, ctx, shown); got != want || events != "complete " {
					t.Errorf("the page shows %q, want %q. The events: %q", got, want, events)
				}
			}
			mu.Lock()
			if got := strings.Join(uploads, ", "); got != c.ends {
				t.Errorf("the requests of the upload: %q, want %q", got, c.ends)
			}
			mu.Unlock()
			if err := chromedp.Run(ctx, chromedp.Reload(), chromedp.WaitVisible("input")); err != nil {
				t.Fatal(err)
			}
			if got := eval[string](t, ctx, shown); (got != "") != (c.action != "") {
				t.Errorf("after a reload, the page shows %q", got)
			}
		})
	}
}
