package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"

	"github.com/Autumn-27/artex/db"
)

// taskAssetMapping starts a visible topology-mapping conversation for the task.
// The asset relationship graph remains sourced directly from the database and
// does not depend on this conversation. The conversation is the audit trail for
// the two human-readable reports (asset relationships + network topology).
func (s *Server) taskAssetMapping(w http.ResponseWriter, r *http.Request) {
	t, ok := s.m.Task(r.PathValue("id"))
	if !ok {
		writeErr(w, http.StatusNotFound, "task not found")
		return
	}
	if s.m.pg == nil || s.chatAgentRef() == nil {
		writeErr(w, http.StatusServiceUnavailable, s.chatUnavailableReason())
		return
	}
	if agentInfo, err := s.m.pg.GetAgentByKey("asset_mapper"); err != nil || agentInfo == nil || !agentInfo.Enabled {
		writeErr(w, http.StatusServiceUnavailable, "Network topology grooming Agent is not enabled")
		return
	}
	taskID, _ := strconv.ParseInt(t.ID, 10, 64)
	message := fmt.Sprintf(`Please reorganize the network topology of task #%d and output two independent results in the same session.

The three-layer area is a hard constraint on the topology of this task and is not a negligible typesetting:
- internet (Internet zone): public network root domain, subdomain name, public IP and external entrance.
- Boundary: Services, gateways, web applications, or endpoints exposed to the outside world; only fall into this layer if there is evidence of public host/URL.
- Internal (internal network area): private IP, loopback/link local address and the business applications, endpoints and databases they carry.
The zone/zone_reason in the node summary is the authoritative classification calculated by the backend based on the real address and asset evidence; the zone must not be overridden by kind alone. If there is no zone or insufficient evidence, it must be marked as "pending confirmation", and cross-zone connections cannot be fabricated.

The output must strictly use the following two first-level headings and cannot be combined into one:
## Asset relationship results
- Only retain the hierarchy and ownership relationships in the asset library based on the real asset data of the current task and its directly related tasks.
- This part is an explanation of the asset relationship diagram. Do not claim that this Agent has rewritten the asset relationship, and do not add assets that are not in the summary.

## Network topology results
- Only organize the three-layer network relationships of Internet entrance, border services, and intranet services, and explain the area to which each node belongs.
- Only connections with real asset evidence are displayed; database nodes are marked with identifiable database types.

Both results can only use real asset data from the current task and its directly related tasks; do not detect targets, do not modify the asset library, and do not describe connections without evidence as verified paths.`, taskID)
	if as := s.m.Assets(); as != nil {
		if graph, err := as.BuildCoverageGraph(taskID, t.ExpID); err == nil {
			type nodeSample struct {
				Key, Kind, Label, Domain, IP, Zone, ZoneReason string
				Port                                           int
				Tested, InScope                                bool
			}
			counts := map[string]int{}
			sample := make([]nodeSample, 0, 60)
			for _, node := range graph.Nodes {
				counts[node.Kind]++
				if len(sample) < 60 {
					sample = append(sample, nodeSample{
						Key: node.Key, Kind: node.Kind, Label: node.Label, Domain: node.Domain,
						IP: node.IP, Port: node.Port, Tested: node.Tested, InScope: node.InScope,
						Zone: node.Zone, ZoneReason: node.ZoneReason,
					})
				}
			}
			edges := graph.Edges
			truncatedEdges := len(edges) > 80
			if truncatedEdges {
				edges = edges[:80]
			}
			snapshot, _ := json.Marshal(map[string]any{
				"nodes_total": len(graph.Nodes), "edges_total": len(graph.Edges),
				"counts_by_kind": counts, "node_sample": sample, "edge_sample": edges,
				"truncated": len(graph.Nodes) > len(sample) || truncatedEdges,
			})
			message += "The real summary of the task asset map just read on the \n\n page is as follows; only explain it based on the summary and task scope to avoid mistaking global assets for cost task assets. Do not fill in the unlisted nodes one by one: \n" + string(snapshot)
		}
	}
	title := fmt.Sprintf("Asset and Network Cleaning · Task #%d", taskID)
	conversation, err := s.m.pg.CreateConversation("asset_mapper", title, nil)
	if err != nil || conversation == nil {
		writeErr(w, http.StatusInternalServerError, "Failed to create topology grooming session")
		return
	}
	if _, err := s.m.pg.AppendConvActivity(conversation.ID, db.Activity{
		Worker: "asset_mapper", Kind: "user", Summary: title, Detail: message,
	}); err != nil {
		writeErr(w, http.StatusInternalServerError, "Failed to write topology grooming session")
		return
	}
	busyKey := s.convBusyKey(conversation.ID)
	s.chatMu.Lock()
	s.chatBusy[busyKey] = true
	s.chatMu.Unlock()
	s.runConversation(conversation, message, busyKey, message)
	writeJSON(w, http.StatusAccepted, map[string]any{
		"status": "accepted", "agent_key": "asset_mapper", "conversation_id": conversation.ID,
	})
}

func (s *Server) taskAssetMappingStatus(w http.ResponseWriter, r *http.Request) {
	t, ok := s.m.Task(r.PathValue("id"))
	if !ok {
		writeErr(w, http.StatusNotFound, "task not found")
		return
	}
	conversations, err := s.m.pg.ListConversations()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	title := fmt.Sprintf("Asset and Network Cleaning · Task #%s", t.ID)
	legacyTitle := fmt.Sprintf("Asset sorting · Task #%s", t.ID)
	for _, conversation := range conversations {
		if conversation.AgentKey != "asset_mapper" || (conversation.Title != title && conversation.Title != legacyTitle) {
			continue
		}
		busyKey := s.convBusyKey(conversation.ID)
		s.chatMu.Lock()
		running := s.chatBusy[busyKey]
		s.chatMu.Unlock()
		// A completed conversation is historical evidence, not an active run.
		// Keep looking so a newer run is not hidden by an older one, and avoid
		// making the client poll a completed conversation after page reload.
		if running {
			writeJSON(w, http.StatusOK, map[string]any{"running": true, "conversation_id": conversation.ID})
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"running": false})
}
