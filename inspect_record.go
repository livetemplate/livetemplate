package livetemplate

import (
	"encoding/json"

	"github.com/livetemplate/livetemplate/inspect"
)

// WithInspect records each update that goes to a browser over a WebSocket in
// rec, which also serves the page that shows the records. Serve the page on
// an address that only you can reach, for example on its own port:
//
//	rec := inspect.NewRecorder(inspect.Info{}, nil)
//	tmpl := livetemplate.Must(livetemplate.New("app", livetemplate.WithInspect(rec)))
//	http.Handle("/", tmpl.Handle(ctrl, livetemplate.AsState(state)))
//	go func() { log.Fatal(http.ListenAndServe("127.0.0.1:8091", rec)) }()
//
// Then open http://localhost:8091/. If you use another host name, put it in
// Info.Hosts.
//
// It is for development. The records hold what your users send and see, also
// what they type into a form, and the page has no authentication.
func WithInspect(rec *inspect.Recorder) Option {
	return func(c *Config) {
		c.Inspect = rec
	}
}

// recordUpdate records one WebSocket update after its send. A send puts the
// message into the queue of the connection, so a write that fails later is not
// in the record. in is the message
// of the browser that the update answers, or nil. The caller checks that
// h.inspect is not nil, so that an app without WithInspect pays only for that
// check.
func (h *liveHandler) recordUpdate(title string, in, out []byte, sendErr error) {
	none := inspect.Stage{Data: inspect.Part[json.RawMessage]{Source: inspect.SourceCore, None: true}}
	stages := map[string]inspect.Stage{"click": none, "up": none}
	if in != nil {
		// The action got the parsed data and can have changed it, so the
		// record reads the message again.
		if msg, err := parseActionFromWebSocket(in); err == nil {
			applyDefaultAction(&msg)
			title = msg.Action
			stages["click"] = inspectStage(inspect.ClickData{Action: msg.Action, Data: msg.Data})
		}
		stages["up"] = inspectStage(inspect.WireData{Transport: "websocket", Bytes: len(in), Message: string(in)})
	}
	stages["encode"] = inspectStage(inspect.MessageData{Bytes: len(out), Message: string(out)})
	if sendErr == nil {
		stages["down"] = inspectStage(inspect.WireData{Transport: "websocket", Bytes: len(out), Message: string(out)})
	}
	h.inspect.Add(inspect.Record{Title: title, Stages: stages})
}

func inspectStage(data any) inspect.Stage {
	b, err := json.Marshal(data)
	if err != nil {
		return inspect.Stage{}
	}
	raw := json.RawMessage(b)
	return inspect.Stage{Data: inspect.Part[json.RawMessage]{Source: inspect.SourceCore, Value: &raw}}
}
