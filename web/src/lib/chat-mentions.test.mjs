import assert from "node:assert/strict";
import test from "node:test";
import { activeMention, mentionSearch, mentionToken, selectedMentions } from "./chat-mentions.ts";

test("mention trigger supports Chinese and cursor placement without hijacking email", () => {
  assert.equal(activeMention("user@example.com", 16), null);
  assert.equal(activeMention("Selected @[Vulnerability #1 X]", 12), null);
  assert.deepEqual(activeMention("View the text behind @vulnerability", 5), { start: 2, end: 5, query: "loopholes" });
  assert.equal(activeMention("@vulnerability\nNext line", 8), null);
});

test("categories, Chinese aliases, IP and keyword search", () => {
  assert.equal(mentionSearch("").categories.length, 11);
  assert.equal(mentionSearch("Ren").categories[0].kind, "task");
  assert.equal(mentionSearch("Task").kind, "task");
  assert.equal(mentionSearch("Task 5").query, "5");
  assert.equal(mentionSearch("task 5").kind, "task");
  assert.equal(mentionSearch("plan").categories[0].kind, "schedule");
  assert.equal(mentionSearch("Scheduled tasks").kind, "schedule");
  assert.equal(mentionSearch("Scheduled tasks night").query, "night");
  assert.equal(mentionSearch("schedule 2").kind, "schedule");
  assert.equal(mentionSearch("schedule 2").query, "2");
  assert.equal(mentionSearch("Leak").categories[0].kind, "finding");
  assert.equal(mentionSearch("loopholes").kind, "finding");
  assert.equal(mentionSearch("VulnerabilitySQL injection").query, "SQL injection");
  assert.equal(mentionSearch("ip 192.0.2.1").kind, "ip");
  assert.equal(mentionSearch("Interface GET /api").query, "GET /api");
  assert.equal(mentionSearch("acme.com").kind, "");
});

test("tokens roundtrip labels and removing one reference preserves its neighbors", () => {
  const first = mentionToken({ kind: "finding", id: 12, label: "Title[1]\nDescription" });
  const second = mentionToken({ kind: "ip", id: 13, label: "192.0.2.1" });
  const value = `Analyze ${first} and ${second}`;
  const selected = selectedMentions(value);
  assert.equal(selected.length, 2);
  assert.equal(selected[0].label, "Bug #12 · Title (1) Description");
  const next = value.slice(0, selected[0].start) + value.slice(selected[0].start + selected[0].token.length);
  assert.equal(selectedMentions(next)[0].token, second);
});

test("all mention kinds use stable tokens and recognize their legacy Chinese form", () => {
 const kinds = ["task", "schedule", "finding", "asset", "company", "endpoint", "ip", "app", "root_domain", "subdomain", "service"];
 const legacy = ["Task", "Scheduled tasks", "loopholes", "assets", "enterprise", "interface", "IP", "Application", "domain name", "subdomain", "service"];
 for (const [i, kind] of kinds.entries()) {
   const token = mentionToken({kind, id:i + 1, label:"Keep username"});
   assert.ok(token.startsWith("@[" + kind + "#"));
   const english = key => "Translated " + key;
   assert.equal(selectedMentions(token, english)[0].label, "Translated mention." + kind + " #" + (i+1) + " · Keep username");
   assert.equal(selectedMentions("@[" + legacy[i] + "#" + (i+1) + "]", english)[0].label, "Translated mention." + kind + " #" + (i+1));
 }
});
test("English display names and old aliases select the same categories", () => {
 for(const [query,kind] of [["Endpoint GET /api","endpoint"],["api GET /api","endpoint"],["Application Example","app"],["Root domain example.com","root_domain"],["root_domain example.com","root_domain"]]) {
   const result=mentionSearch(query); assert.equal(result.kind,kind); assert.notEqual(result.query,query);
 }
 assert.equal(mentionSearch("application").kind,"app");
 assert.equal(mentionSearch("root d").categories[0].kind,"root_domain");
 assert.equal(selectedMentions("@[unknown#2]").length,0);
});
