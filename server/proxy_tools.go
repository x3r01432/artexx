package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strconv"
	"strings"

	actool "github.com/Autumn-27/norma/tool"
)

func parseTaskIDArg(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s), "#"))
	}
	var n int64
	if json.Unmarshal(raw, &n) == nil && n > 0 {
		return strconv.FormatInt(n, 10)
	}
	return ""
}

func (s *Server) toolListProxyPool() actool.CoreTool {
	return roTool("list_proxy_pool",
		"View the current global egress proxy, list of proxy pool nodes (with ID, name, health status, egress IP), and custom proxy routes for all task/session containers.",
		objSchema(map[string]any{}),
		func(context.Context, json.RawMessage) (actool.Result, error) {
			entries, activeID, _ := s.m.ProxyPoolSnapshot()
			rt := s.ensureRouteRuntime()
			rt.mu.RLock()
			routesCopy := make([]ContainerProxyRoute, 0, len(rt.routes))
			for _, r := range rt.routes {
				routesCopy = append(routesCopy, r)
			}
			rt.mu.RUnlock()

			globalRaw := strings.TrimSpace(s.m.GlobalProxy())
			globalDisplay := "direct"
			if globalRaw != "" {
				globalDisplay = maskSecrets(globalRaw)
			}
			routes := make([]map[string]any, 0, len(routesCopy))
			for _, r := range routesCopy {
				cp := r
				eff, _ := s.effectiveProxyDisplay(&cp)
				routes = append(routes, map[string]any{
					"scope":           r.Scope,
					"owner_id":        r.OwnerID,
					"mode":            r.Mode,
					"proxy_pool_id":   r.ProxyPoolID,
					"proxy_url":       maskSecrets(r.ProxyURL),
					"effective_proxy": eff,
					"note":            r.Note,
					"updated_at":      r.UpdatedAt,
				})
			}
			return jsonResult(map[string]any{
				"global_proxy":   globalDisplay,
				"active_pool_id": activeID,
				"entries":        entries,
				"routes":         routes,
			})
		})
}

func (s *Server) toolSetTaskProxy() actool.CoreTool {
	return wrTool("set_task_proxy",
		"Set the egress proxy or proxy pool for the sandbox container of the specified task (save and immediately take effect on the transparent gateway and packet capture proxy). \n"+
			"- mode=pool: Use the agent pool to automatically rotate (follow the current healthy active node) \n"+
			"- mode=proxy: Bind the proxy pool specified node (pass proxy_pool_id, support node ID or name) or custom proxy (pass proxy_url) \n"+
			"- mode=direct: Force direct connection (bypass global proxy/proxy pool) \n"+
			"- mode=inherit: restore inheritance of global export proxy settings",
		objSchema(map[string]any{
			"task_id":       strParam("Target task ID (such as \"5\")"),
			"mode":          map[string]any{"type": "string", "enum": []string{"inherit", "direct", "pool", "proxy"}, "description": "Proxy mode: pool=automatic rotation of proxy pool, proxy=specified node or custom URL, direct=direct connection, inherit=inherit global"},
			"proxy_pool_id": strParam("Optional (when mode=proxy): proxy pool node ID or name, which can be viewed with list_proxy_pool"),
			"proxy_url":     strParam("Optional (when mode=proxy and proxy_pool_id is not passed): Custom proxy URL, such as socks5://host:1080 or http://user:pass@host:8080"),
			"note":          strParam("Optional: Route notes"),
		}, "task_id", "mode"),
		func(_ context.Context, in json.RawMessage) (actool.Result, error) {
			var a struct {
				TaskID      json.RawMessage `json:"task_id"`
				Mode        string          `json:"mode"`
				ProxyPoolID string          `json:"proxy_pool_id"`
				ProxyURL    string          `json:"proxy_url"`
				Note        string          `json:"note"`
			}
			if err := json.Unmarshal(in, &a); err != nil {
				return actool.Errorf("Invalid parameter: " + err.Error()), nil
			}
			taskID := parseTaskIDArg(a.TaskID)
			if taskID == "" {
				return actool.Errorf("task_id cannot be empty"), nil
			}
			t, ok := s.m.Task(taskID)
			if !ok {
				return actool.Errorf(fmt.Sprintf("Task #%s does not exist", taskID)), nil
			}
			mode := strings.ToLower(strings.TrimSpace(a.Mode))
			if mode == "" {
				if strings.TrimSpace(a.ProxyPoolID) != "" || strings.TrimSpace(a.ProxyURL) != "" {
					mode = "proxy"
				} else {
					return actool.Errorf("mode cannot be empty"), nil
				}
			}
			route, err := s.setContainerProxyRoute("task", t.ID, ProxyRouteInput{
				Mode:        mode,
				ProxyPoolID: a.ProxyPoolID,
				ProxyURL:    a.ProxyURL,
				Note:        a.Note,
			})
			if err != nil {
				return actool.Errorf("Failed to set task agent: " + err.Error()), nil
			}
			view, globalDisplay := s.containerProxyRouteView("task", t.ID)
			return jsonResult(map[string]any{
				"task_id":         t.ID,
				"task_name":       t.lifecycleSnapshot().Name,
				"scope":           route.Scope,
				"owner_id":        route.OwnerID,
				"mode":            view.Mode,
				"proxy_pool_id":   view.ProxyPoolID,
				"proxy_url":       view.ProxyURL,
				"effective_proxy": view.EffectiveProxy,
				"global_proxy":    globalDisplay,
				"note":            view.Note,
			})
		})
}

// seedProxyToolBindings adds list_proxy_pool and set_task_proxy bindings ONCE
// on existing DBs so chat agents can manage task proxies immediately.
func (s *Server) seedProxyToolBindings() {
	const flag = "proxy_tool_bindings_v1"
	if v, _, _ := s.m.pg.GetSetting(flag); v == "true" {
		return
	}
	for _, agentKey := range []string{"auto", "mainagent", "pentest"} {
		if err := s.m.pg.AddAgentToToolBinding(agentKey, []string{"list_proxy_pool", "set_task_proxy"}); err != nil {
			log.Printf("[%s] Default binding of proxy tool failed: %v", agentKey, err)
			return
		}
	}
	_ = s.m.pg.SetSetting(flag, "true")
}
