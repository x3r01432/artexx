package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"
	actool "github.com/Autumn-27/norma/tool"
)

func parseInt64Flexible(raw json.RawMessage) (int64, bool) {
	if len(raw) == 0 {
		return 0, false
	}
	var n int64
	if json.Unmarshal(raw, &n) == nil && n > 0 {
		return n, true
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		s = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s), "#"))
		if v, err := strconv.ParseInt(s, 10, 64); err == nil && v > 0 {
			return v, true
		}
	}
	return 0, false
}

func parseInt64SliceFlexible(raws []json.RawMessage) ([]int64, error) {
	out := make([]int64, 0, len(raws))
	seen := map[int64]bool{}
	for _, r := range raws {
		id, ok := parseInt64Flexible(r)
		if !ok {
			return nil, fmt.Errorf("Invalid task ID: %s", string(r))
		}
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out, nil
}

func serverClockMeta(now time.Time) (string, string, int) {
	_, offsetSec := now.Zone()
	return now.Format(time.RFC3339), time.Local.String(), offsetSec / 60
}

func (s *Server) toolListTaskSchedules() actool.CoreTool {
	return roTool("list_task_schedules",
		"View all scheduled calendar tasks (including current server time and time zone, rule type, start and end time, associated tasks, agent configuration, status and next trigger time).",
		objSchema(map[string]any{}),
		func(context.Context, json.RawMessage) (actool.Result, error) {
			if s.m.pg == nil {
				return actool.Errorf("Database not initialized"), nil
			}
			items, err := s.m.pg.ListTaskSchedules()
			if err != nil {
				return actool.Errorf("Query plan task failed: " + err.Error()), nil
			}
			dtos := make([]map[string]any, 0, len(items))
			for _, item := range items {
				dtos = append(dtos, s.scheduleDTO(item))
			}
			srvTime, srvTZ, srvOffset := serverClockMeta(time.Now())
			return jsonResult(map[string]any{
				"server_time":               srvTime,
				"server_timezone":           srvTZ,
				"server_utc_offset_minutes": srvOffset,
				"schedules":                 dtos,
			})
		})
}

func (s *Server) toolCreateTaskSchedule() actool.CoreTool {
	return wrTool("create_task_schedule",
		"Create a scheduled calendar task and automatically control the running and pausing of one or more tasks according to the specified calendar time window (and optionally bind an exit agent/agent pool). \n"+
			"- schedule_type=weekly: Repeat on a weekly basis, fill in 1-7 for weekdays (1=Monday...7=Sunday), start_time is required (HH:MM), end_time is optional (leaving it blank means it will continue to run after the start; earlier than start_time means it spans from midnight to the next day). \n"+
			"- schedule_type=once: one-time or across multiple days, run_date is required (YYYY-MM-DD), end_date is optional (YYYY-MM-DD), start_time is required, end_time is optional. \n"+
			"- Before creating, you can use list_task_schedules to check the current server_time, or use list_tasks to check the task ID.",
		objSchema(map[string]any{
			"name":              strParam("Plan name (required)"),
			"schedule_type":     map[string]any{"type": "string", "enum": []string{"once", "weekly"}, "description": "Rule type: once=one-time, weekly=repeat every week"},
			"start_time":        strParam("Start time, format HH:MM (such as 18:00)"),
			"end_time":          strParam("End time, format HH:MM (optional; leave blank = continue to run, less than start_time = end the next day)"),
			"run_date":          strParam("Start date YYYY-MM-DD (required when schedule_type=once)"),
			"end_date":          strParam("End date YYYY-MM-DD (optional, only used when schedule_type=once spans multiple days)"),
			"weekdays":          map[string]any{"type": "array", "items": map[string]any{"type": "integer"}, "description": "Weekly list 1-7 that repeats by week (1=Monday...7=Sunday; required when schedule_type=weekly)"},
			"timezone_mode":     map[string]any{"type": "string", "enum": []string{"beijing", "system"}, "description": "Time zone mode: beijing=Beijing time (default), system=server current time zone"},
			"enabled":           map[string]any{"type": "boolean", "description": "Whether to enable, default true"},
			"start_immediately": map[string]any{"type": "boolean", "description": "Whether to run the associated task immediately after saving, default false"},
			"task_ids":          map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "List of associated task IDs (can be passed as a number or string)"},
			"proxy_mode":        map[string]any{"type": "string", "enum": []string{"inherit", "direct", "pool", "proxy"}, "description": "Optional: Agent mode to apply to the associated task when the schedule is triggered"},
			"proxy_pool_id":     strParam("Optional (when proxy_mode=proxy): proxy pool node ID or name"),
			"proxy_url":         strParam("Optional (when proxy_mode=proxy and proxy_pool_id is not specified): Custom proxy URL"),
		}, "name", "schedule_type", "start_time"),
		func(_ context.Context, in json.RawMessage) (actool.Result, error) {
			if s.m.pg == nil {
				return actool.Errorf("Database not initialized"), nil
			}
			var a struct {
				Name             string            `json:"name"`
				Enabled          *bool             `json:"enabled"`
				TimezoneMode     string            `json:"timezone_mode"`
				ScheduleType     string            `json:"schedule_type"`
				RunDate          string            `json:"run_date"`
				EndDate          string            `json:"end_date"`
				Weekdays         []int             `json:"weekdays"`
				StartTime        string            `json:"start_time"`
				EndTime          string            `json:"end_time"`
				StartImmediately bool              `json:"start_immediately"`
				TaskIDs          []json.RawMessage `json:"task_ids"`
				ProxyMode        string            `json:"proxy_mode"`
				ProxyPoolID      string            `json:"proxy_pool_id"`
				ProxyURL         string            `json:"proxy_url"`
			}
			if err := json.Unmarshal(in, &a); err != nil {
				return actool.Errorf("Invalid parameter: " + err.Error()), nil
			}
			taskIDs, err := parseInt64SliceFlexible(a.TaskIDs)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			enabled := true
			if a.Enabled != nil {
				enabled = *a.Enabled
			}
			req := scheduleRequest{
				Name:             a.Name,
				Enabled:          &enabled,
				TimezoneMode:     a.TimezoneMode,
				ScheduleType:     a.ScheduleType,
				RunDate:          a.RunDate,
				EndDate:          a.EndDate,
				Weekdays:         a.Weekdays,
				StartTime:        a.StartTime,
				EndTime:          a.EndTime,
				StartImmediately: a.StartImmediately,
				ProxyMode:        a.ProxyMode,
				ProxyPoolID:      a.ProxyPoolID,
				ProxyURL:         a.ProxyURL,
				TaskIDs:          taskIDs,
			}
			input := s.scheduleInput(req, nil)
			if err := s.validateScheduleProxy(&input, nil); err != nil {
				return actool.Errorf("Invalid proxy configuration: " + err.Error()), nil
			}
			item, err := s.m.pg.CreateTaskSchedule(input)
			if err != nil {
				return actool.Errorf("Failed to create scheduled task: " + err.Error()), nil
			}
			s.applyScheduleProxyToTasks(item)
			if req.StartImmediately && item.Enabled {
				s.runScheduleTasks(item)
			}
			return jsonResult(s.scheduleDTO(item))
		})
}

func (s *Server) toolUpdateTaskSchedule() actool.CoreTool {
	return wrTool("update_task_schedule",
		"Modify an existing scheduled calendar task (only the fields to be changed are passed in, and the unpassed fields keep their original values). You can modify the time window, week, associated tasks, start/stop status, or agent/agent pool configuration.",
		objSchema(map[string]any{
			"schedule_id":       strParam("Scheduled task ID to be modified (required)"),
			"name":              strParam("Optional: new name"),
			"enabled":           map[string]any{"type": "boolean", "description": "Optional: Enable or pause the plan"},
			"schedule_type":     map[string]any{"type": "string", "enum": []string{"once", "weekly"}, "description": "Optional: rule type"},
			"timezone_mode":     map[string]any{"type": "string", "enum": []string{"beijing", "system"}, "description": "Optional: time zone mode"},
			"run_date":          strParam("Optional: Start date YYYY-MM-DD"),
			"end_date":          strParam("Optional: end date YYYY-MM-DD (clear by passing empty string)"),
			"weekdays":          map[string]any{"type": "array", "items": map[string]any{"type": "integer"}, "description": "Optional: list of days 1-7"},
			"start_time":        strParam("Optional: Start time HH:MM"),
			"end_time":          strParam("Optional: end time HH:MM (pass an empty string to indicate continuous operation)"),
			"start_immediately": map[string]any{"type": "boolean", "description": "Optional: whether to run immediately"},
			"task_ids":          map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Optional: Replace the associated task ID list"},
			"proxy_mode":        map[string]any{"type": "string", "enum": []string{"inherit", "direct", "pool", "proxy"}, "description": "Optional: proxy mode"},
			"proxy_pool_id":     strParam("Optional: Agent pool node ID or name"),
			"proxy_url":         strParam("Optional: Custom proxy URL"),
		}, "schedule_id"),
		func(_ context.Context, in json.RawMessage) (actool.Result, error) {
			if s.m.pg == nil {
				return actool.Errorf("Database not initialized"), nil
			}
			var a struct {
				ScheduleID       json.RawMessage   `json:"schedule_id"`
				Name             *string           `json:"name"`
				Enabled          *bool             `json:"enabled"`
				TimezoneMode     *string           `json:"timezone_mode"`
				ScheduleType     *string           `json:"schedule_type"`
				RunDate          *string           `json:"run_date"`
				EndDate          *string           `json:"end_date"`
				Weekdays         *[]int            `json:"weekdays"`
				StartTime        *string           `json:"start_time"`
				EndTime          *string           `json:"end_time"`
				StartImmediately *bool             `json:"start_immediately"`
				TaskIDs          *[]json.RawMessage `json:"task_ids"`
				ProxyMode        *string           `json:"proxy_mode"`
				ProxyPoolID      *string           `json:"proxy_pool_id"`
				ProxyURL         *string           `json:"proxy_url"`
			}
			if err := json.Unmarshal(in, &a); err != nil {
				return actool.Errorf("Invalid parameter: " + err.Error()), nil
			}
			id, ok := parseInt64Flexible(a.ScheduleID)
			if !ok {
				return actool.Errorf("schedule_id is invalid"), nil
			}
			old, err := s.m.pg.GetTaskSchedule(id)
			if err != nil {
				return actool.Errorf(fmt.Sprintf("Scheduled task #%d does not exist", id)), nil
			}
			trimClock := func(v string) string {
				if len(v) >= 5 {
					return v[:5]
				}
				return v
			}
			req := scheduleRequest{
				Name:             old.Name,
				Enabled:          &old.Enabled,
				TimezoneMode:     old.TimezoneMode,
				ScheduleType:     old.ScheduleType,
				RunDate:          old.RunDate,
				EndDate:          old.EndDate,
				Weekdays:         old.Weekdays,
				StartTime:        trimClock(old.StartTime),
				EndTime:          trimClock(old.EndTime),
				StartImmediately: old.StartImmediately,
				ProxyMode:        old.ProxyMode,
				ProxyPoolID:      old.ProxyPoolID,
				ProxyURL:         old.ProxyURL,
				TaskIDs:          old.TaskIDs,
			}
			if a.Name != nil {
				req.Name = *a.Name
			}
			if a.Enabled != nil {
				req.Enabled = a.Enabled
			}
			if a.TimezoneMode != nil {
				req.TimezoneMode = *a.TimezoneMode
			}
			if a.ScheduleType != nil {
				req.ScheduleType = *a.ScheduleType
			}
			if a.RunDate != nil {
				req.RunDate = *a.RunDate
			}
			if a.EndDate != nil {
				req.EndDate = *a.EndDate
			}
			if a.Weekdays != nil {
				req.Weekdays = *a.Weekdays
			}
			if a.StartTime != nil {
				req.StartTime = *a.StartTime
			}
			if a.EndTime != nil {
				req.EndTime = *a.EndTime
			}
			if a.StartImmediately != nil {
				req.StartImmediately = *a.StartImmediately
			}
			if a.TaskIDs != nil {
				ids, perr := parseInt64SliceFlexible(*a.TaskIDs)
				if perr != nil {
					return actool.Errorf(perr.Error()), nil
				}
				req.TaskIDs = ids
			}
			if a.ProxyMode != nil {
				req.ProxyMode = *a.ProxyMode
			}
			if a.ProxyPoolID != nil {
				req.ProxyPoolID = *a.ProxyPoolID
			}
			if a.ProxyURL != nil {
				req.ProxyURL = *a.ProxyURL
			}

			input := s.scheduleInput(req, old)
			if err := s.validateScheduleProxy(&input, old); err != nil {
				return actool.Errorf("Invalid proxy configuration: " + err.Error()), nil
			}
			item, err := s.m.pg.UpdateTaskSchedule(id, input)
			if err != nil {
				return actool.Errorf("Update scheduled task failed: " + err.Error()), nil
			}
			s.applyScheduleProxyToTasks(item)
			return jsonResult(s.scheduleDTO(item))
		})
}

func (s *Server) toolDeleteTaskSchedule() actool.CoreTool {
	return wrTool("delete_task_schedule",
		"Delete the specified scheduled calendar task (its associated task itself will not be deleted).",
		objSchema(map[string]any{
			"schedule_id": strParam("Scheduled task ID to be deleted (required)"),
		}, "schedule_id"),
		func(_ context.Context, in json.RawMessage) (actool.Result, error) {
			if s.m.pg == nil {
				return actool.Errorf("Database not initialized"), nil
			}
			var a struct {
				ScheduleID json.RawMessage `json:"schedule_id"`
			}
			if err := json.Unmarshal(in, &a); err != nil {
				return actool.Errorf("Invalid parameter: " + err.Error()), nil
			}
			id, ok := parseInt64Flexible(a.ScheduleID)
			if !ok {
				return actool.Errorf("schedule_id is invalid"), nil
			}
			if _, err := s.m.pg.GetTaskSchedule(id); err != nil {
				return actool.Errorf(fmt.Sprintf("Scheduled task #%d does not exist", id)), nil
			}
			if err := s.m.pg.DeleteTaskSchedule(id); err != nil {
				return actool.Errorf("Failed to delete scheduled task: " + err.Error()), nil
			}
			return jsonResult(map[string]any{"deleted": true, "schedule_id": id})
		})
}

// seedScheduleToolBindings binds calendar schedule tools to chat agents ONCE
// on existing DBs so users can create/manage calendar schedules from chat.
func (s *Server) seedScheduleToolBindings() {
	const flag = "schedule_tool_bindings_v1"
	if v, _, _ := s.m.pg.GetSetting(flag); v == "true" {
		return
	}
	keys := []string{"list_task_schedules", "create_task_schedule", "update_task_schedule", "delete_task_schedule"}
	for _, agentKey := range []string{"auto", "mainagent", "pentest"} {
		if err := s.m.pg.AddAgentToToolBinding(agentKey, keys); err != nil {
			log.Printf("[%s] Calendar planning tool default binding failed: %v", agentKey, err)
			return
		}
	}
	_ = s.m.pg.SetSetting(flag, "true")
}
