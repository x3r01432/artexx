package server

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/Autumn-27/artex/db"
)

// generateFindingReport requeues the existing reporter workflow for a finding.
// This is intentionally separate from report_finding: a restart can leave a
// finding persisted while the one-shot trigger conversation is gone.
func (s *Server) generateFindingReport(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt(r, "id")
	if !ok || id <= 0 {
		writeErr(w, http.StatusBadRequest, "bad finding id")
		return
	}
	f, err := s.m.pg.GetFinding(id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if f == nil {
		writeErr(w, http.StatusNotFound, "finding not found")
		return
	}
	if f.NodeID == nil || *f.NodeID <= 0 {
		writeErr(w, http.StatusConflict, "The vulnerability has no available exploration nodes and cannot generate reproduction steps.")
		return
	}
	reporter, err := s.m.pg.GetAgentByKey("reporter")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if reporter == nil || !reporter.Enabled {
		writeErr(w, http.StatusConflict, "Report Agent is not enabled, please enable reporter in Agent Management")
		return
	}
	if s.resolveChatAgent(&db.Conversation{AgentKey: reporter.Key}) == nil {
		writeErr(w, http.StatusServiceUnavailable, s.chatUnavailableReason())
		return
	}
	if s.ctx.Err() != nil {
		writeErr(w, http.StatusServiceUnavailable, "Service is stopping")
		return
	}

	var taskID int64
	var taskDesc, taskGoal string
	if f.TaskID != nil {
		taskID = *f.TaskID
		if task := s.m.ResolveTask(strconv.FormatInt(taskID, 10)); task != nil {
			taskDesc, taskGoal = task.Description, task.Goal
		}
	}
	message := manualFindingReportMessage(f, taskID)
	conversation, err := s.m.pg.CreateConversation("reporter", fmt.Sprintf("Vulnerability Report · finding#%d", f.ID), nil)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "Failed to create report dialog: "+err.Error())
		return
	}
	if err := s.m.pg.SetFindingReportConversationID(f.ID, conversation.ID); err != nil {
		writeErr(w, http.StatusInternalServerError, "Correlation reporting dialog failed: "+err.Error())
		return
	}
	s.StartTriggeredRunWithConversation(
		"reporter",
		fmt.Sprintf("Manually generated steps and reports · finding#%d", f.ID),
		message,
		taskID,
		false,
		taskDesc,
		taskGoal, conversation.ID,
	)
	writeJSON(w, http.StatusAccepted, map[string]any{
		"queued":          true,
		"agent_key":       "reporter",
		"finding_id":      f.ID,
		"finding_node_id": *f.NodeID,
		"conversation_id": conversation.ID,
	})
}

func manualFindingReportMessage(f *db.DBFinding, taskID int64) string {
	var b strings.Builder
	b.WriteString("[Manual Regeneration Steps and Report] This is a registered vulnerability. Please generate structured reproduction steps and a complete detailed report for this vulnerability; do not create a new vulnerability record, and do not modify or delete the original evidence. \n")
	fmt.Fprintf(&b, "Independent vulnerability record ID (finding_id) = %d; Discovery node ID (finding_node_id) = %d. \n", f.ID, *f.NodeID)
	if taskID > 0 {
		fmt.Fprintf(&b, "Source task ID=%d. \n", taskID)
	}
	b.WriteString("First read the current evidence list and version of get_finding_traffic(finding_id), and then read the node details and task execution records; only use the actual saved request, response and execution evidence, and do not invent steps or data packets. \n")
	b.WriteString("The report must include \"Overview\", \"Impact and Hazards\", \"Affected Scope\", \"Reproduction Steps\", \"Root Cause Analysis\" and \"Remediation Suggestions\", and be fully expanded according to \"Step 1, Step 2...\" in the recurrence steps. Packets can only reference real traffic to which the vulnerability has been bound. \n")
	b.WriteString("Finally, update_finding_report is called: finding_id uses the discovery node ID, evidence_version uses the evidence version just read; the report body is saved as Markdown.")
	return b.String()
}
