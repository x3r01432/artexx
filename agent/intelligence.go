package agent

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/Autumn-27/artex/db"
	actool "github.com/Autumn-27/norma/tool"
)

// Missing host/setting means off. Rechecked on every write for running sessions.
var IntelligenceEnabled func() bool
var IntelligenceRecord func(context.Context, int64, int64, string, db.IntelligenceInput) (int64, error)
var CredentialRecorded func()

func intelligenceEnabled() bool { return IntelligenceEnabled != nil && IntelligenceEnabled() }
func intelligenceSchema() map[string]any {
	return obj(map[string]any{
		"kind":       map[string]any{"type": "string", "enum": []string{"credential", "lead", "sensitive_data"}},
		"title":      str("A short title that does not contain passwords, tokens or sensitive data."),
		"content":    str("information actually obtained. Credentials use JSON strings to save accounts/passwords/Tokens, etc.; sensitive data only has a small number of samples, quantities and file locations, and it is prohibited to paste the entire database"),
		"evidence":   str("True source: command/request/response/file location and key observations, fabrication is prohibited"),
		"confidence": map[string]any{"type": "string", "enum": []string{"observed", "inferred"}},
		"status":     str("Credentials unverified/verified/invalid; clues pending/in_progress/dismissed/converted; sensitive data suspected/confirmed/dismissed. When omitted, the default is conservative. verified requires real proof of successful authentication."),
		"asset_ids":  map[string]any{"type": "array", "items": map[string]any{"type": "integer"}},
	}, "kind", "title", "content", "evidence", "confidence")
}
func (t *ToolSet) saveIntelligence(ctx context.Context, nodeID int64, in db.IntelligenceInput) (int64, error) {
	if !intelligenceEnabled() || IntelligenceRecord == nil {
		return 0, fmt.Errorf("Automatic recording of mission intelligence is turned off")
	}
	taskID := t.taskID
	if taskID <= 0 {
		taskID = RunInfoFrom(ctx).TaskID
	}
	if taskID <= 0 {
		return 0, fmt.Errorf("Mission intelligence requires current mission context")
	}
	if nodeID <= 0 {
		nodeID = t.ownerNode
	}
	if nodeID <= 0 {
		nodeID = RunInfoFrom(ctx).IntentID
	}
	id, err := IntelligenceRecord(ctx, taskID, nodeID, t.worker, in)
	if err == nil {
		t.writes.Intelligence++
	}
	return id, err
}
func (t *ToolSet) recordIntelligence() actool.CoreTool {
	return writeTool("record_intelligence", "Record the credentials, important clues, or sensitive data actually obtained for the current task. Tasks and execution sources are bound by the system; credential discovery does not equal verification success. Duplicate records will be deduplicated. There is already insert_assets.auth to automatically register credentials, so there is no need to call it repeatedly.", intelligenceSchema(), func(ctx context.Context, raw json.RawMessage) (actool.Result, error) {
		var in db.IntelligenceInput
		if err := json.Unmarshal(raw, &in); err != nil {
			return actool.Errorf("Invalid intelligence parameter"), nil
		}
		id, err := t.saveIntelligence(ctx, 0, in)
		if err != nil {
			return actool.Errorf(err.Error()), nil
		}
		return actool.Text(fmt.Sprintf("intelligence recorded: %d", id)), nil
	})
}
func intelligenceWorkflow(ctx context.Context, tools []actool.CoreTool) ([]actool.CoreTool, string) {
	enabled := intelligenceEnabled() && RunInfoFrom(ctx).TaskID > 0
	out := make([]actool.CoreTool, 0, len(tools))
	hasRecord := false
	hasFact := false
	for _, tool := range tools {
		if tool.Name() == "record_intelligence" {
			if !enabled {
				continue
			}
			hasRecord = true
		}
		if tool.Name() == "record_fact" {
			raw, _ := json.Marshal(tool.InputSchema())
			var schema map[string]any
			if json.Unmarshal(raw, &schema) == nil {
				props, _ := schema["properties"].(map[string]any)
				if props != nil {
					delete(props, "intelligence")
					if enabled {
						props["intelligence"] = map[string]any{"type": "array", "maxItems": 20, "description": "Write back intelligence once with the facts, the fields are the same as record_intelligence; there is no need to call this tool separately", "items": intelligenceSchema()}
						hasFact = true
					}
				}
				tool = DecorateTool(tool, tool.Description(), schema)
			}
		}
		out = append(out, tool)
	}
	guide := ""
	if enabled && (hasRecord || hasFact) {
		guide = "\n\n**Task intelligence recording is enabled**: When credentials, clues worthy of follow-up, or real sensitive data are found, they are immediately written back in a structured manner without waiting for the user to ask questions; check for omissions before ending. record_fact can be written back together with the intelligence array, which is supported for each fact/batch facts element; record_intelligence is used for individual records (if available). insert_assets.auth has been automatically registered by the backend, do not call it repeatedly. Only new and valuable information is recorded, and ordinary fingerprint/port status is still only used as fact. The title is prohibited from containing secret original text; the text contains the actual content and source. Credentials are not verified by default, and will be marked verified only if the actual authentication is successful; inference must be inferred; write type, quantity, small number of samples, and file locations for sensitive data, and do not stick to the entire library."
	}
	return out, guide
}
