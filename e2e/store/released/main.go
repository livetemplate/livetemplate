// This program is an app with core v0.39.12, for released_test.go.
package main

import (
	"fmt"
	"log"
	"net"
	"net/http"
	"os"

	"github.com/livetemplate/livetemplate"
	"github.com/livetemplate/livetemplate/pubsub"
	"github.com/redis/go-redis/v9"
)

type state struct {
	Count int    `lvt:"persist"`
	Note  string `lvt:"persist"`
}

type controller struct{}

func (controller) Set(s state, ctx *livetemplate.Context) (state, error) {
	s.Count, s.Note = ctx.GetInt("count"), ctx.GetString("note")
	return s, nil
}

func (controller) Add(s state, _ *livetemplate.Context) (state, error) {
	s.Count++
	return s, nil
}

type header struct{}

func (header) Identify(*http.Request) (string, error) { return "", nil }

func (header) GetSessionGroup(r *http.Request, _ string) (string, error) {
	return r.Header.Get("X-Group"), nil
}

func main() {
	client := redis.NewClient(&redis.Options{Addr: os.Args[1]})
	tmpl, err := livetemplate.New("app", livetemplate.WithSessionStore(livetemplate.NewRedisSessionStore(client)), livetemplate.WithAuthenticator(header{}),
		livetemplate.WithPubSubBroadcaster(pubsub.NewRedisBroadcaster(client)), livetemplate.WithParseFiles(os.Args[2]))
	if err != nil {
		log.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("http://%s\n", listener.Addr())
	log.Fatal(http.Serve(listener, tmpl.Handle(controller{}, livetemplate.AsState(&state{}))))
}
