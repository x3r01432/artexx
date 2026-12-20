package agent

import (
	"strings"

	"github.com/Autumn-27/artex/db"
)

// constraintBlock renders this task's operation constraints (task_constraints) as a
// high-priority block appended to the planner/worker system prompt. allow/deny are
// grouped; empty string when there are no constraints (or ts is nil). The framing
// deliberately puts these ABOVE the exploration/expansion heuristics so a declared
// boundary wins the tug-of-war against "chase another entry surface".
func constraintBlock(ts *db.ExplorationStore) string {
	if ts == nil {
		return ""
	}
	rows, err := ts.ListConstraints()
	if err != nil || len(rows) == 0 {
		return ""
	}
	var allow, deny []string
	for _, c := range rows {
		text := strings.TrimSpace(c.Text)
		if text == "" {
			continue
		}
		if c.Kind == "allow" {
			allow = append(allow, "- "+text)
		} else {
			deny = append(deny, "- "+text)
		}
	}
	if len(allow) == 0 && len(deny) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n\n [Operation constraints (highest priority, overriding all exploration/expansion heuristics below; every intention is generated and every action must be self-checked before executing an action to see if it is violated, otherwise no progress will be made)]:")
	if len(allow) > 0 {
		b.WriteString("Operations allowed by \n: \n")
		b.WriteString(strings.Join(allow, "\n"))
	}
	if len(deny) > 0 {
		b.WriteString("Operations prohibited by \n: \n")
		b.WriteString(strings.Join(deny, "\n"))
	}
	b.WriteString("\n (Discovering a new target/new port/new host outside the constraints does not equal authorization: unless it falls within the allowed scope above, it is recorded as an out-of-scope fact and skipped, and no intents or actions may be derived for it.)")
	return b.String()
}
