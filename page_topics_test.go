package livetemplate

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/livetemplate/livetemplate/pubsub"
	"github.com/redis/go-redis/v9"
)

type roomState struct {
	Room   string
	Joined bool
	Text   string
	Heard  string
	Runs   int
}

// roomApp has the Mount of a test. Each page shows its room and the news that it heard.
type roomApp struct {
	set       string
	mount     func(s *roomState, ctx *Context) error
	onConnect func(ctx *Context) error
	act       func(s *roomState, ctx *Context) error
}

func (a *roomApp) Mount(s roomState, ctx *Context) (roomState, error) {
	Reads(ctx, a.set)
	s.Runs++
	err := a.mount(&s, ctx)
	s.Room = ctx.GetString("room")
	return s, err
}

func (a *roomApp) OnConnect(s roomState, ctx *Context) (roomState, error) {
	if a.onConnect != nil {
		return s, a.onConnect(ctx)
	}
	return s, nil
}

func (a *roomApp) Hear(s roomState, ctx *Context) (roomState, error) {
	s.Heard += "[" + ctx.GetString("text") + "]"
	return s, nil
}

func (a *roomApp) Act(s roomState, ctx *Context) (roomState, error) {
	return s, a.act(&s, ctx)
}

const roomPage = `<p>run {{.Runs}} in room {{.Room}}.{{.Text}}</p><b>{{.Heard}}</b>`

// roomACL refuses the topics that a test puts into it. "broken" gives a fault and no refusal.
type roomACL struct{ refused sync.Map }

func (a *roomACL) check(topic, _ string, _ *http.Request) (bool, error) {
	if is, _ := a.refused.Load(topic); is == "broken" {
		return false, errors.New("no database")
	} else if is != nil {
		return false, nil
	}
	return true, nil
}

type roomWorld struct {
	*roomApp
	*roomACL
	t       *testing.T
	h       LiveHandler
	address string
}

func newRooms(t *testing.T, mount func(s *roomState, ctx *Context) error, opts ...Option) *roomWorld {
	t.Helper()
	w := &roomWorld{roomApp: &roomApp{set: t.Name(), mount: mount}, roomACL: &roomACL{}, t: t}
	opts = append(opts, WithAuthenticator(&fixedGroupAuth{groupID: "g"}), WithMessageRateLimit(0, 0), WithTopicACL(w.check))
	_, w.address, w.h = setupTopicServerH(t, w.roomApp, AsState(&roomState{}), roomPage, opts...)
	return w
}

func (w *roomWorld) open(room string) *testPage {
	w.t.Helper()
	return openTestPage(w.t, w.address+"?room="+room)
}

// link follows a link, and waits until the page shows it.
func link(p *testPage, room string) {
	p.t.Helper()
	p.send("__navigate__", map[string]any{"room": room})
	p.waitFor("in room " + room + ".")
}

func (w *roomWorld) say(topic, text string) {
	w.t.Helper()
	if err := w.h.Publish(topic, "Hear", map[string]any{"text": text}); err != nil {
		w.t.Fatal(err)
	}
}

// hears checks which of the topics the page hears. The last one is a mark: the page has it, so
// all news before it had time to arrive.
func (w *roomWorld) hears(p *testPage, when string, want map[string]bool) {
	w.t.Helper()
	var texts []string
	for topic := range want {
		w.say(topic, topic+" "+when)
	}
	for topic, is := range want {
		text := "[" + topic + " " + when + "]"
		if !is {
			text = "-" + text
		}
		texts = append(texts, text)
	}
	w.say("lvt:session:g", "end "+when)
	p.waitFor("[end " + when + "]")
	shown := p.shown()
	for _, text := range texts {
		not, isNot := strings.CutPrefix(text, "-")
		if strings.Contains(shown, strings.TrimPrefix(text, "-")) == isNot {
			w.t.Errorf("%s: the page shows %s, want %s (not: %v)", when, shown, not, isNot)
		}
	}
}

func self(ctx *Context) error { return ctx.Subscribe(ctx.SelfTopic()) }

// follow is a helper of an app, with one place in the code for all its topics.
//
//go:noinline
func follow(ctx *Context, topic string) error { return ctx.Subscribe(topic) }

func joinRoom(ctx *Context) error { return ctx.Subscribe("room/" + ctx.GetString("room")) }

// After a link from room 1 to room 2, the page has the news of room 2 only.
func TestTopicsOfALink(t *testing.T) {
	t.Parallel()
	w := newRooms(t, func(_ *roomState, ctx *Context) error { return errors.Join(self(ctx), joinRoom(ctx)) })
	p, other := w.open("1"), w.open("1")
	w.hears(p, "first", map[string]bool{"room/1": true, "room/2": false})
	link(p, "2")
	w.hears(p, "after the link", map[string]bool{"room/1": false, "room/2": true})
	w.hears(other, "in the other tab", map[string]bool{"room/1": true, "room/2": false})
	link(p, "1")
	w.hears(p, "back", map[string]bool{"room/1": true, "room/2": false})
}

// Each app here works without the rule: a Mount that runs again must take nothing away from it.
func TestTopicsOfSomeMounts(t *testing.T) {
	t.Parallel()
	once := func(is func(s *roomState, ctx *Context) bool) func(*roomState, *Context) error {
		return func(s *roomState, ctx *Context) error {
			if is(s, ctx) {
				if err := ctx.Subscribe("news"); err != nil {
					return err
				}
			}
			return errors.Join(self(ctx), joinRoom(ctx))
		}
	}
	for name, mount := range map[string]func(*roomState, *Context) error{
		"each":        once(func(*roomState, *Context) bool { return true }),
		"new connect": once(func(_ *roomState, ctx *Context) bool { return ctx.IsNewConnect() }),
		"not initial": once(func(_ *roomState, ctx *Context) bool { return !ctx.IsInitialMount() }),
		"no action":   once(func(_ *roomState, ctx *Context) bool { return ctx.Action() == "" }),
		"once": once(func(s *roomState, _ *Context) bool {
			was := s.Joined
			s.Joined = true
			return !was
		}),
		"by one function": func(s *roomState, ctx *Context) error {
			if !s.Joined {
				s.Joined = true
				if err := follow(ctx, "news"); err != nil {
					return err
				}
			}
			return errors.Join(self(ctx), follow(ctx, "room/"+ctx.GetString("room")))
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newRooms(t, mount)
			p := w.open("1")
			has := func(when, room, notRoom string) {
				t.Helper()
				w.hears(p, when, map[string]bool{"news": true, "room/" + room: true, "room/" + notRoom: false})
			}
			has("first", "1", "2")
			link(p, "2")
			has("after a link", "2", "1")
			Changed(context.Background(), w.set)
			p.waitFor("run 3 ")
			has("after Changed", "2", "1")
			if err := w.h.Remount("news"); err != nil {
				t.Fatal(err)
			}
			p.waitFor("run 4 ")
			has("after Remount", "2", "1")
		})
	}
}

// This app does by hand what core does now, and only if the room changes.
func TestTopicsByHand(t *testing.T) {
	t.Parallel()
	w := newRooms(t, func(s *roomState, ctx *Context) error {
		if err := self(ctx); err != nil {
			return err
		}
		room := ctx.GetString("room")
		if room == s.Room {
			return nil
		}
		if s.Room != "" {
			ctx.Unsubscribe("room/" + s.Room)
		}
		if err := ctx.Subscribe("room/" + room); err != nil {
			return err
		}
		if room == "9" {
			return errors.New("no database")
		}
		return nil
	})
	p := w.open("1")
	w.hears(p, "first", map[string]bool{"room/1": true})
	Changed(context.Background(), w.set)
	p.waitFor("run 2 ")
	w.hears(p, "after Changed", map[string]bool{"room/1": true})
	link(p, "2")
	w.hears(p, "after a link", map[string]bool{"room/1": false, "room/2": true})
	before := p.count()
	p.send("__navigate__", map[string]any{"room": "9"})
	waitUntil(t, func() string {
		if p.count() == before {
			return "the link with an error got no answer"
		}
		return ""
	})
	w.hears(p, "after an error", map[string]bool{"room/2": true, "room/9": false})
}

// What an action or OnConnect asked for stays, also if Mount asked for it too.
func TestTopicsOfActions(t *testing.T) {
	t.Parallel()
	w := newRooms(t, func(_ *roomState, ctx *Context) error { return errors.Join(self(ctx), joinRoom(ctx)) })
	w.onConnect = func(ctx *Context) error { return ctx.Subscribe("connect") }
	w.act = func(s *roomState, ctx *Context) error {
		s.Text = "did " + ctx.GetString("do") + ctx.GetString("topic")
		if ctx.GetString("do") == "leave" {
			ctx.Unsubscribe(ctx.GetString("topic"))
			return nil
		}
		return ctx.Subscribe(ctx.GetString("topic"))
	}
	act := func(p *testPage, do, topic string) {
		p.send("act", map[string]any{"do": do, "topic": topic})
		p.waitFor("did " + do + topic)
	}
	p := w.open("1")
	act(p, "join", "by/action")
	act(p, "join", "room/1")
	link(p, "2")
	w.hears(p, "after the link", map[string]bool{"connect": true, "by/action": true, "room/1": true, "room/2": true})
	act(p, "leave", "room/1")
	act(p, "leave", "room/2")
	w.hears(p, "after Unsubscribe", map[string]bool{"connect": true, "by/action": true, "room/1": false, "room/2": false})
	link(p, "3")
	w.hears(p, "in room 3", map[string]bool{"connect": true, "room/1": false, "room/2": false, "room/3": true})

	// A new connection starts again: Mount and OnConnect ask, and no action does.
	w.hears(w.open("3"), "on a new connection", map[string]bool{"connect": true, "by/action": false, "room/1": false, "room/3": true})
}

// A Mount with an error changes nothing, also if the error comes from its work.
func TestTopicsAfterAnError(t *testing.T) {
	t.Parallel()
	var first *Context
	w := newRooms(t, func(s *roomState, ctx *Context) error {
		if err := errors.Join(self(ctx), joinRoom(ctx)); err != nil {
			return err
		}
		if !s.Joined {
			s.Joined, first = true, ctx
			return ctx.Subscribe("news")
		}
		switch ctx.GetString("room") {
		case "error":
			ctx.Unsubscribe("room/1")
			ctx.Unsubscribe("news")
			_ = first.Subscribe("late") // as work of the first Mount does
			return errors.New("no database")
		case "panic":
			panic("a fault of the app")
		}
		return nil
	})
	p := w.open("1")
	for _, room := range []string{"error", "panic"} {
		before := p.count()
		p.send("__navigate__", map[string]any{"room": room})
		waitUntil(t, func() string {
			if p.count() == before {
				return "no answer"
			}
			return ""
		})
		w.hears(p, "after "+room, map[string]bool{"room/1": true, "room/" + room: false})
	}
	link(p, "2")
	w.hears(p, "after a link", map[string]bool{"room/1": false, "room/2": true, "news": true, "late": true})
}

// An action that changes what its page reads runs Mount again in its own turn.
func TestTopicsOfAnOwnChange(t *testing.T) {
	t.Parallel()
	w := newRooms(t, func(s *roomState, ctx *Context) error {
		return errors.Join(self(ctx), ctx.Subscribe("text/"+cmp.Or(s.Text, "none")))
	})
	w.act = func(s *roomState, ctx *Context) error {
		s.Text = "new"
		Changed(ctx, w.set)
		return nil
	}
	p := w.open("1")
	p.send("act", nil)
	p.waitFor("run 2 ", ".new")
	w.hears(p, "after the action", map[string]bool{"text/none": false, "text/new": true})
}

type slowRoomState struct {
	Topic string `lvt:"persist,sync"`
	Heard string
	Runs  int
}

// slowRoomApp loads in the background. The work of the second Mount runs inside it, because the
// tab sync changed the data while the first work ran.
type slowRoomApp struct {
	free chan struct{}
	fail atomic.Bool
}

func (a *slowRoomApp) Mount(s slowRoomState, ctx *Context) (slowRoomState, error) {
	s.Runs++
	Async(ctx, func(ctx context.Context) (int, error) {
		select {
		case <-a.free:
		case <-ctx.Done():
		}
		if a.fail.Load() {
			return 0, errors.New("no database")
		}
		return 0, nil
	}, func(s slowRoomState, _ int, err error) (slowRoomState, error) { return s, err })
	return s, errors.Join(ctx.Subscribe(ctx.SelfTopic()), ctx.Subscribe("topic/"+s.Topic))
}

func (a *slowRoomApp) Set(s slowRoomState, ctx *Context) (slowRoomState, error) {
	s.Topic = ctx.GetString("topic")
	return s, nil
}

func (a *slowRoomApp) Hear(s slowRoomState, ctx *Context) (slowRoomState, error) {
	s.Heard += "[" + ctx.GetString("text") + "]"
	return s, nil
}

// After a tab sync, the topics follow Mount. If the work of Mount fails inside it, they do not.
func TestTopicsOfATabSync(t *testing.T) {
	t.Parallel()
	for _, fails := range []bool{false, true} {
		t.Run(fmt.Sprintf("fails=%v", fails), func(t *testing.T) {
			t.Parallel()
			app := &slowRoomApp{free: make(chan struct{})}
			address, h := serveTasks(t, app, AsState(&slowRoomState{Topic: "a"}), `<p>run {{.Runs}} {{.Topic}}</p><b>{{.Heard}}</b><i>{{.lvt.Error "_general"}}</i>`)
			p := openTestPage(t, address)
			if fails {
				app.fail.Store(true)
			}
			q := openTestPage(t, address)
			q.send("set", map[string]any{"topic": "b"})
			q.waitFor(" b")
			time.Sleep(quiet) // until the tab sync of p waits for the work, or ran
			close(app.free)
			time.Sleep(quiet)
			for _, topic := range []string{"topic/a", "topic/b", "lvt:session:g"} {
				if err := h.Publish(topic, "Hear", map[string]any{"text": topic}); err != nil {
					t.Fatal(err)
				}
			}
			if fails {
				p.waitFor("[topic/a]", "-[topic/b]", "[lvt:session:g]")
			} else {
				p.waitFor("-[topic/a]", "[topic/b]", "[lvt:session:g]")
			}
		})
	}
}

// If TopicACL now refuses a topic, the page loses it, also if the app ignores the error. A
// check that fails for a different reason says nothing about the right.
func TestTopicsOfARefusal(t *testing.T) {
	t.Parallel()
	mount := func(_ *roomState, ctx *Context) error {
		_, _ = ctx.Subscribe("news"), joinRoom(ctx)
		return self(ctx)
	}
	again := func(w *roomWorld, p *testPage, run string) {
		if err := w.h.Remount("lvt:session:g"); err != nil {
			t.Fatal(err)
		}
		p.waitFor("run " + run + " ")
	}
	t.Run("ignored", func(t *testing.T) {
		w := newRooms(t, mount)
		p := w.open("1")
		w.refused.Store("news", "broken")
		again(w, p, "2")
		w.hears(p, "after a fault", map[string]bool{"news": true, "room/1": true})
		w.refused.Store("news", "refused")
		again(w, p, "3")
		w.hears(p, "after a refusal", map[string]bool{"news": false, "room/1": true})
		w.refused.Store("room/2", "refused")
		link(p, "2")
		w.hears(p, "in a room without the right", map[string]bool{"room/1": false, "room/2": false})
		w.refused.Delete("room/2")
		again(w, p, "5")
		w.hears(p, "with the right again", map[string]bool{"room/1": false, "room/2": true})
	})
	t.Run("by an action", func(t *testing.T) {
		w := newRooms(t, mount)
		w.act = func(s *roomState, ctx *Context) error { _ = joinRoom(ctx); s.Text = "acted"; return nil }
		p := w.open("1")
		w.refused.Store("room/1", "refused")
		p.send("act", map[string]any{"room": "1"})
		p.waitFor("acted")
		w.hears(p, "after a refusal", map[string]bool{"news": true, "room/1": false})
	})
	t.Run("at the first connect", func(t *testing.T) { // the page stays open, with what it got before
		w := newRooms(t, func(_ *roomState, ctx *Context) error {
			if err := self(ctx); err != nil {
				return err
			}
			return joinRoom(ctx)
		})
		w.refused.Store("room/1", "refused")
		p := openTestPageAfter(t, w.address+"?room=1", 1)
		w.hears(p, "after a refusal", map[string]bool{"room/1": false})
	})
}

// News of the old room can wait while the Mount of a link runs. They do not come to the new
// room, and a topic that stays loses nothing.
// Not beside other tests, because a broadcaster that starts wakes each page of the process.
func TestTopicsWhileMountRuns(t *testing.T) {
	for _, servers := range []int{1, 2} {
		t.Run(fmt.Sprintf("servers=%d", servers), func(t *testing.T) {
			inside, free := make(chan struct{}), make(chan struct{})
			mr := miniredis.RunT(t)
			var w, from *roomWorld
			for range servers {
				client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
				t.Cleanup(func() { _ = client.Close() })
				b := pubsub.NewRedisBroadcaster(client)
				t.Cleanup(func() { _ = b.Close() })
				w, from = newRooms(t, func(_ *roomState, ctx *Context) error {
					if err := errors.Join(self(ctx), ctx.Subscribe("news"), ctx.Subscribe("*/all"), joinRoom(ctx)); err != nil {
						return err
					}
					if ctx.GetString("room") == "2" {
						inside <- struct{}{}
						<-free
					}
					return nil
				}, WithPubSubBroadcaster(b)), cmp.Or(from, w)
			}
			from = cmp.Or(from, w)
			p := w.open("1")
			p.send("__navigate__", map[string]any{"room": "2"})
			receive(t, "Mount", inside)
			for _, topic := range []string{"room/1", "news", "city/all", "room/2"} {
				from.say(topic, topic)
			}
			waitUntil(t, func() string {
				if n := len(w.h.(*liveHandler).registry.GetByGroup("g")[0].DispatchChan); n < 4 { // a Changed can be there too
					return fmt.Sprintf("%d messages wait, want at least 4", n)
				}
				return ""
			})
			free <- struct{}{}
			p.waitFor("in room 2.", "[news]", "[city/all]", "[room/2]", "-[room/1]")
		})
	}
}

// boundState has a BeforeMount, as a type of a library that an app embeds.
type boundState struct{ Room, Heard string }

func (s *boundState) BeforeMount(ctx *Context) error {
	s.Room = ctx.GetString("room")
	return errors.Join(self(ctx), joinRoom(ctx))
}

type boundApp struct{}

func (boundApp) Hear(s boundState, ctx *Context) (boundState, error) {
	s.Heard += "[" + ctx.GetString("text") + "]"
	return s, nil
}

func TestTopicsOfBeforeMount(t *testing.T) {
	t.Parallel()
	address, h := serveTasks(t, boundApp{}, AsState(&boundState{}), `<p>in room {{.Room}}.</p><b>{{.Heard}}</b>`)
	p := openTestPage(t, address+"?room=1")
	link(p, "2")
	for _, topic := range []string{"room/1", "room/2"} {
		if err := h.Publish(topic, "Hear", map[string]any{"text": topic}); err != nil {
			t.Fatal(err)
		}
	}
	p.waitFor("[room/2]", "-[room/1]")
}

// countingBroadcaster counts the commands for topics.
type countingBroadcaster struct {
	*pubsub.RedisBroadcaster
	mu    sync.Mutex
	calls []string
}

func (b *countingBroadcaster) note(call string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.calls = append(b.calls, call)
}

func (b *countingBroadcaster) forget() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.calls = nil
}

func (b *countingBroadcaster) SubscribeToTopicChannel(topic string) error {
	b.note("+" + topic)
	return b.RedisBroadcaster.SubscribeToTopicChannel(topic)
}

func (b *countingBroadcaster) UnsubscribeFromTopicChannel(topic string) error {
	b.note("-" + topic)
	return b.RedisBroadcaster.UnsubscribeFromTopicChannel(topic)
}

func (b *countingBroadcaster) SubscribeToTopicPattern(topic string) error {
	b.note("+" + topic)
	return b.RedisBroadcaster.SubscribeToTopicPattern(topic)
}

func (b *countingBroadcaster) UnsubscribeFromTopicPattern(topic string) error {
	b.note("-" + topic)
	return b.RedisBroadcaster.UnsubscribeFromTopicPattern(topic)
}

// The news come from a different server. Redis gets a command only for a topic that changes.
// Not beside other tests, because a broadcaster that starts wakes each page of the process.
func TestTopicsOfTwoServers(t *testing.T) {
	mr := miniredis.RunT(t)
	mount := func(_ *roomState, ctx *Context) error {
		return errors.Join(self(ctx), ctx.Subscribe("city/*"), joinRoom(ctx))
	}
	serve := func() (*roomWorld, *countingBroadcaster) {
		client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
		t.Cleanup(func() { _ = client.Close() })
		b := &countingBroadcaster{RedisBroadcaster: pubsub.NewRedisBroadcaster(client)}
		t.Cleanup(func() { _ = b.Close() })
		return newRooms(t, mount, WithPubSubBroadcaster(b)), b
	}
	w, calls := serve()
	from, _ := serve()
	wantCalls := func(when string, want ...string) {
		t.Helper()
		waitUntil(t, func() string {
			calls.mu.Lock()
			defer calls.mu.Unlock()
			if !slices.Equal(calls.calls, want) {
				return fmt.Sprintf("%s: the commands are %v, want %v", when, calls.calls, want)
			}
			return ""
		})
		calls.forget()
	}

	calls.forget()
	p := w.open("1")
	wantCalls("at the connect", "+lvt:session:g", "+city/*", "+room/1")
	from.hears(p, "first", map[string]bool{"room/1": true, "room/2": false, "city/a": true})
	link(p, "2")
	wantCalls("after a link", "+room/2", "-room/1") // first the new one
	from.hears(p, "after the link", map[string]bool{"room/1": false, "room/2": true, "city/a": true})
	Changed(context.Background(), w.set)
	p.waitFor("run 3 ")
	from.hears(p, "after Changed", map[string]bool{"room/2": true, "city/a": true})
	wantCalls("after Changed")
	_ = p.ws.Close()
	waitUntil(t, func() string {
		calls.mu.Lock()
		defer calls.mu.Unlock()
		if got := slices.Sorted(slices.Values(calls.calls)); !slices.Equal(got, []string{"-city/*", "-lvt:session:g", "-room/2"}) {
			return fmt.Sprintf("after the end: the commands are %v", got)
		}
		return ""
	})
}

// A goroutine of the app can still use the Context of a Mount that ended.
func TestTopicsBesideMount(t *testing.T) {
	t.Parallel()
	var late sync.WaitGroup
	w := newRooms(t, func(_ *roomState, ctx *Context) error {
		for i := range 4 {
			late.Go(func() {
				time.Sleep(time.Duration(i) * time.Millisecond)
				_ = ctx.Subscribe(fmt.Sprint("late/", i))
				ctx.Unsubscribe("none")
			})
		}
		return errors.Join(self(ctx), joinRoom(ctx))
	})
	p := w.open("1")
	for i := range 20 {
		link(p, fmt.Sprint(i))
	}
	late.Wait()
	w.hears(p, "at the end", map[string]bool{"room/18": false, "room/19": true, "late/3": true})
}

// After many links, the page has only its last room.
func TestTopicsAfterManyLinks(t *testing.T) {
	t.Parallel()
	w := newRooms(t, func(_ *roomState, ctx *Context) error { return errors.Join(self(ctx), joinRoom(ctx)) })
	p := w.open("0")
	for i := range 50 {
		link(p, fmt.Sprint(i%7))
	}
	waitUntil(t, func() string {
		for _, conn := range w.h.(*liveHandler).registry.GetByGroup("g") {
			if topics := w.h.(*liveHandler).registry.SubscribedTopics(conn); len(topics) != 2 {
				return fmt.Sprintf("the page has the topics %v", topics)
			}
		}
		return ""
	})
}
