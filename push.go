package livetemplate

import (
	"cmp"
	"encoding/json"
	"log/slog"
	"slices"

	"github.com/livetemplate/livetemplate/internal/send"
)

// Push sends an event with data to the element with this id, one time. A script or an attribute of
// the page hears it, for example to draw new points in a chart or to play a sound:
//
//	ctx.Push("sales", "points", newPoints)
//
//	document.getElementById("sales").addEventListener("points", (e) => chart.add(e.detail))
//
//	<ul id="sales" lvt-el:addClass:on:points="hot">
//
// The event goes to the tab whose method ran, with the update of this method. So the element can be
// new in this update. It works with and without a WebSocket: in an action, in the end of an upload,
// in a push, and in the result of an Async or a Stream with the ctx of its method. The event also
// goes out if the action returns an error.
//
// Core keeps no event. If the connection breaks, the event is lost, so data that the page needs
// later belongs in the state. For other tabs, call Publish: each tab then runs its own method.
//
// event is a name of your app in small letters, without a colon or a space. The client refuses the
// name of an event of the browser, such as "click", because this would start an action.
//
// data is sent as JSON, as it is now. If it cannot become JSON, no event goes out, and the log has
// an error. In Mount and OnConnect, and beside a redirect to a different page, the log has a
// warning and no event goes out.
func (c *Context) Push(id, event string, data any) {
	if c.shared == nil {
		return
	}
	pushed := send.PushedEvent{To: id, Event: event}
	if data != nil {
		text, err := json.Marshal(data)
		if err != nil {
			slog.Error("ctx.Push has data that cannot become JSON, so no event goes out",
				slog.String("component", "context"),
				slog.String("id", id),
				slog.String("event", event),
				slog.Any("error", err))
			return
		}
		pushed.Data = json.RawMessage(text)
	}
	c.shared.addEvent(pushed)
}

// addEvent keeps an event for the update of the method. The work of an Async can call Push in a
// goroutine of its own. The event then goes out with the result.
func (s *contextShared) addEvent(event send.PushedEvent) {
	for {
		before := s.events.Load()
		if s.events.CompareAndSwap(before, joinEvents(before, &[]send.PushedEvent{event})) {
			return
		}
	}
}

func joinEvents(first, then *[]send.PushedEvent) *[]send.PushedEvent {
	if first == nil || then == nil {
		return cmp.Or(first, then)
	}
	all := slices.Concat(*first, *then)
	return &all
}

func (c *Context) dropEvents(method string) {
	if c.shared != nil {
		c.shared.dropEvents(method)
	}
}

// dropEvents is for a method whose events no update can bring.
func (s *contextShared) dropEvents(method string) {
	if events := s.events.Swap(nil); events != nil {
		slog.Warn("ctx.Push calls in "+method+" are ignored (call Push in an action)",
			slog.String("component", "live_handler"),
			slog.Int("dropped", len(*events)))
	}
}

// dropEvents is for a redirect. No page is there that hears the events.
func (o *outcome) dropEvents(t *turn) {
	if o.events != nil {
		slog.Warn("ctx.Push calls beside a redirect are ignored, because the page goes away",
			t.attrs(slog.Int("dropped", len(*o.events)))...)
	}
	o.events = nil
}
