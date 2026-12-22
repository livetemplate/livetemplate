package exampleapp

import "encoding/json"

// RecordingFile is the path of the recording, from the root of the module.
// e2e/inspect :: TestRecordExample writes it.
const RecordingFile = "inspect/exampleapp/data/recording.json"

// Step is one update of the recording. The JSON field order is the order of
// the file, so a change here changes every byte after it.
type Step struct {
	Name      string            `json:"name"`
	State     State             `json:"state"`
	Frames    []Frame           `json:"frames"`
	FullTree  json.RawMessage   `json:"fullTree"`
	Expected  string            `json:"expected"` // the live part, from html/template
	Page      string            `json:"page"`     // the live part, from the browser
	Mutations []json.RawMessage `json:"mutations"`
}

// Frame is one WebSocket message. Dir is "to browser" or "to server", and
// Size is the length of Data in bytes as it was sent.
type Frame struct {
	Dir  string          `json:"dir"`
	Size int             `json:"bytes"`
	Data json.RawMessage `json:"data"`
}
