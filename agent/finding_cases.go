package agent

import (
	"context"
	actool "github.com/Autumn-27/norma/tool"
)

type findingReviewKey struct{}

// Historical consolidation has a narrower capability set than new reporting.
func WithFindingCaseReview(ctx context.Context) context.Context {
	return context.WithValue(ctx, findingReviewKey{}, true)
}
func isFindingCaseReview(ctx context.Context) bool {
	v, _ := ctx.Value(findingReviewKey{}).(bool)
	return v
}

func historicalFindingCaseTools(tools []actool.CoreTool) []actool.CoreTool {
	allowed := map[string]bool{}
	for _, name := range []string{"search_finding_duplicates", "get_finding_record", "merge_finding_records", "get_finding_case", "update_finding_case_report", "complete_finding_case_review", "get_finding_traffic", "traffic_search", "traffic_get", "traffic_blob", "get_task_node_detail", "list_task_findings", "get_task_graph", "list_task_worker_traces", "get_task_worker_trace", "Read"} {
		allowed[name] = true
	}
	out := make([]actool.CoreTool, 0, len(tools))
	for _, tool := range tools {
		if allowed[tool.Name()] {
			out = append(out, tool)
		}
	}
	return out
}

// This guidance is appended to the runtime prompt, including editable old prompts.
// Never reintroduce unbound tools or recreate a deleted Reporter.
func findingCaseWorkflow(key string, tools []actool.CoreTool) ([]actool.CoreTool, string) {
	if key != "reporter" {
		return tools, ""
	}
	has := map[string]bool{}
	for _, t := range tools {
		has[t.Name()] = true
	}
	if !has["search_finding_duplicates"] || !has["merge_finding_records"] || !has["get_finding_case"] || !has["update_finding_case_report"] {
		return tools, ""
	}
	return tools, `

[Compilation of multiple reports of the same vulnerability] This independent report will be retained and other original reports will not be covered. The old guideline of stopping the report after the default report is completed is expanded here: save this report first, then search_finding_duplicates(finding_id=independent record ID) to read the candidate summary of the same task in pages (sorted by score; strong=same vulnerability type and asset overlap, check first; weak=do not have the same vulnerability type and asset overlap at the same time, check with hit_reasons, for reference only), and get_finding_record to view the evidence as needed. Vulnerability types, titles, tokens, similar login entries, or high, medium and low levels cannot be combined; the target, interface, parameters, permission boundaries, root cause and actual verification evidence must be checked. Only the same task can be processed, respecting revoked/deprecated finding_case_blocks.
[Judgment Criteria] AI will directly make the final judgment and complete the merger, and no more suggestions will be submitted for manual selection or confirmation. Endpoints/routes, processors or backend components, susceptible parameters, permission boundaries, missing checks and actual verification evidence must be checked: if the evidence is sufficient to determine that they belong to the same actual defect/root cause, directly call merge_finding_records(task_id,finding_ids,title,reason) to complete the merge; if the evidence indicates that they belong to different code paths/different defects, or there is insufficient evidence to confirm the same root cause, keep it independent (must not be forcibly merged solely based on similar vulnerability types, assets, titles, tokens or login entries). Do not report repeatedly, delete records or re-detect targets. When automatically organizing historical records, only records within this scope can be processed, and records outside the scope cannot be added (existing group members can be used as report context).
When the merge is successful or there is a case_id, get_finding_case records the actual version and reads all members in pages. Get_finding_record and get_finding_traffic read the original report, PoC and saved traffic as needed. When the root cause is clear, the return will not be blocked by the unified report, and you should try your best to save the unified report with update_finding_case_report later; if it cannot be completed this time, the folder will display "Unified report to be updated", and it will be run by subsequent reporters or manually completed. When saving, the unified report must still contain an overview, impact, preconditions, recurrence steps, evidence, PoC, root cause analysis, and repair suggestions sections, and must not be cut into half; the rating and severity_reason must be based on the verified impact, and cannot be directly taken from the highest level of the member. Centrally provide the preconditions, complete execution sequence, how to connect input and output, complete runnable scripts and commands, and do not scatter necessary steps into the original report; missing conditions and unverified steps are marked truthfully. If there is a version conflict, re-read the material and generate it. You cannot just change the version and try again. Each member still has independent reporting, ratings and evidence. Configuration is not bypassed when the tool is closed.`
}

const historicalFindingReviewGuidance = `

[Historical sorting mode, giving priority to old report writing and automatic traffic binding guidance] This time, AI will automatically judge and complete the merge of existing reports. Even if the original report is empty or needs to be updated, only missing conditions are recorded, update_finding_report, report_finding, bind_finding_traffic is never called, the original title, rating, status, evidence or report is not modified, Bash is not executed, files are written, or the target is re-probed.
First, use get_finding_record to read the records within this range one by one. The existing original reports will be directly reused as judgment materials without repeated writing. The same actual defect is only inspected within this scope, and existing evidence can be read as needed. When the evidence clearly points to the same endpoint/routing, processor or backend component, parameter or missing check, etc., call merge_finding_records directly to complete the merge; when the structured evidence shows that they belong to different code paths or lack sufficient root cause evidence, remain independent (only similar types, assets, titles, tokens, or login entries are not enough to merge). Merge proposals that are no longer submitted for manual selection or confirmation must adhere to the same task restrictions and retracted/rejected merge blocks.
History mode prohibits calls to update_finding_report, report_finding, bind_finding_traffic, does not modify the original title, rating, status, evidence or report, does not execute Bash, write files, or reprobe the target. Existing or newly created folders should read all members and try to use update_finding_case_report to write a complete and latest unified report; the merge is not blocked due to the temporary lack of reports. When it is not completed, the folder displays "Unified Report to be updated", which can be completed by subsequent runs or manually. The unified report is separate material and does not cover the original report. Finally, complete_finding_case_review must be called, submitting verdict (independent or merged only), reason, and root_cause_evidence for each finding_id to be judged, and providing a summary. Root cause evidence should describe specific same/different examinations and sources of evidence. It can be declared completed only after the server-side acceptance is passed. Historical sorting can only process this range, and records outside the range cannot be added. Report truthfully when tools are unavailable or fail acceptance, not just claim completion in natural language.`
