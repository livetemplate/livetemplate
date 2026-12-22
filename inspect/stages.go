package inspect

import (
	_ "embed"
	"encoding/json"
)

//go:embed stages.json
var stagesJSON []byte

// Stages returns the stages of core and the client, with their rules, in the
// order of an update. NewRecorder uses them when Info.Catalogue has none.
func Stages() []StageInfo {
	var stages []StageInfo
	if err := json.Unmarshal(stagesJSON, &stages); err != nil {
		panic("inspect: stages.json: " + err.Error())
	}
	return stages
}
