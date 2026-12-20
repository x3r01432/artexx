"use client";

import * as React from "react";

import Link from "next/link";

import {
  BoxIcon,
  ExternalLinkIcon,
  PlayIcon,
  RefreshCwIcon,
  RotateCcwIcon,
  SquareIcon,
  Trash2Icon,
} from "lucide-react";
import { toast } from "sonner";
import { ContainerProxyControlSection } from "@/components/proxy-route-selector";

import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Label } from "@/components/ui/label";
import {
  Popover,
  PopoverContent,
  PopoverDescription,
  PopoverHeader,
  PopoverTitle,
  PopoverTrigger,
} from "@/components/ui/popover";
import { useLiveTranslation } from "@/i18n/use-live-translation";
import { api } from "@/lib/api";
import type { SandboxContainerInfo } from "@/lib/types";

function fmtBytes(n?: number): string {
  if (!n || n <= 0) return "0 B";
  if (n >= 1 << 30) return `${(n / (1 << 30)).toFixed(2)} GiB`;
  if (n >= 1 << 20) return `${(n / (1 << 20)).toFixed(1)} MiB`;
  if (n >= 1 << 10) return `${(n / (1 << 10)).toFixed(1)} KiB`;
  return `${n} B`;
}

function fmtUptime(startedAt?: string): string {
  if (!startedAt) return "-";
  const ts = Date.parse(startedAt);
  if (Number.isNaN(ts)) return "-";
  const sec = Math.max(0, Math.floor((Date.now() - ts) / 1000));
  if (sec < 60) return `${sec}s`;
  const min = Math.floor(sec / 60);
  if (min < 60) return `${min}m ${sec % 60}s`;
  const hr = Math.floor(min / 60);
  if (hr < 24) return `${hr}h ${min % 60}m`;
  return `${Math.floor(hr / 24)}d ${hr % 24}h`;
}

export function SessionSandboxControl({
  conversationId,
  sandboxScope,
  sandboxOwnerId,
  running: chatRunning,
}: {
  conversationId: number;
  sandboxScope?: string;
  sandboxOwnerId?: string;
  running: boolean;
}) {
  const { isEn } = useLiveTranslation();
  const L = (zh: string, en: string) => (isEn ? en : zh);

  const scope = sandboxScope === "task" ? "task" : "session";
  const ownerID = sandboxOwnerId ?? `conv-${conversationId}`;
  const taskBound = scope === "task";
  const boxZh = taskBound ? "task sandbox" : "session sandbox";
  const boxEn = taskBound ? "Task sandbox" : "Session sandbox";
  const [open, setOpen] = React.useState(false);
  const [info, setInfo] = React.useState<SandboxContainerInfo | null>(null);
  const [loading, setLoading] = React.useState(false);
  const [busy, setBusy] = React.useState<"" | "start" | "stop" | "recreate" | "remove">("");
  const [recreateOpen, setRecreateOpen] = React.useState(false);
  const [clearWorkspace, setClearWorkspace] = React.useState(false);
  const [removeOpen, setRemoveOpen] = React.useState(false);

  const reqSeqRef = React.useRef(0);

  const fetchInfo = React.useCallback(
    async (withStats: boolean, silent = false) => {
      const seq = ++reqSeqRef.current;
      if (!silent) setLoading(true);
      try {
        const res = await api.sandboxContainer(scope, ownerID, withStats);
        if (seq === reqSeqRef.current) {
          setInfo(res);
        }
      } catch {
        // Ignore transient poll errors; popover refresh button lets user retry.
      } finally {
        if (seq === reqSeqRef.current && !silent) {
          setLoading(false);
        }
      }
    },
    [scope, ownerID],
  );

  React.useEffect(() => {
    reqSeqRef.current += 1;
    setInfo(null);
    void fetchInfo(false);
  }, [fetchInfo]);

  React.useEffect(() => {
    if (!open) return;
    void fetchInfo(true);
  }, [open, fetchInfo]);

  // Refresh container status whenever a chat turn starts or completes (tool calls
  // lazily create/start the container mid-turn).
  const prevRunningRef = React.useRef(chatRunning);
  React.useEffect(() => {
    if (prevRunningRef.current !== chatRunning) {
      void fetchInfo(open, true);
    }
    prevRunningRef.current = chatRunning;
  }, [chatRunning, open, fetchInfo]);

  // Poll while a chat turn is running (every 2s until the container reports running,
  // then every 5s) or while the popover is open so live status never stays stale.
  const infoState = info?.state;
  React.useEffect(() => {
    if (infoState === "local") return;
    if (!chatRunning && !open) return;
    const intervalMs = chatRunning && infoState !== "running" ? 2000 : 5000;
    const timer = window.setInterval(() => {
      if (document.visibilityState === "visible") {
        void fetchInfo(open, true);
      }
    }, intervalMs);
    return () => window.clearInterval(timer);
  }, [chatRunning, open, infoState, fetchInfo]);

  React.useEffect(() => {
    if (infoState === "local") return;
    const onVisibility = () => {
      if (document.visibilityState === "visible") {
        void fetchInfo(open, true);
      }
    };
    document.addEventListener("visibilitychange", onVisibility);
    return () => document.removeEventListener("visibilitychange", onVisibility);
  }, [open, infoState, fetchInfo]);

  // Hide completely when running in local (non-Docker) mode.
  if (!info || info.state === "local") {
    return null;
  }

  const running = info.state === "running";
  const exists = info.state !== "missing";

  let stateLabel = info.state;
  if (info.state === "running") stateLabel = L("Sandbox running", "Sandbox Running");
  else if (info.state === "created") stateLabel = L("Sandbox starting", "Sandbox Starting");
  else if (info.state === "exited") stateLabel = L("Sandbox has stopped", "Sandbox Stopped");
  else if (info.state === "missing") stateLabel = L("Sandbox not created", "Sandbox Standby");
  else if (info.state === "error") stateLabel = L("Sandbox exception", "Sandbox Error");

  let dotClass = "bg-muted-foreground/50";
  if (running) dotClass = "bg-emerald-500";
  else if (info.state === "created") dotClass = "bg-amber-500";
  else if (info.state === "error") dotClass = "bg-red-500";

  const handleStart = async () => {
    setBusy("start");
    try {
      const res = await api.startSandboxContainer(scope, ownerID);
      reqSeqRef.current += 1;
      setInfo(res);
      toast.success(L(`${boxZh} container started`, `${boxEn} container started`));
    } catch (e) {
      toast.error(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy("");
    }
  };

  const handleStop = async () => {
    setBusy("stop");
    try {
      const res = await api.stopSandboxContainer(scope, ownerID);
      reqSeqRef.current += 1;
      setInfo(res);
      toast.success(L(`${boxZh} Container stopped (memory released)`, `${boxEn} container stopped`));
    } catch (e) {
      toast.error(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy("");
    }
  };

  const executeRecreate = async () => {
    const wipe = clearWorkspace;
    setRecreateOpen(false);
    setClearWorkspace(false);
    setBusy("recreate");
    try {
      const res = await api.recreateSandboxContainer(scope, ownerID, { clear_workspace: wipe });
      reqSeqRef.current += 1;
      setInfo(res);
      toast.success(
        wipe
          ? L(`${boxZh} has rebuilt and cleared the workspace`, `${boxEn} recreated with clean workspace`)
          : L(`${boxZh} was rebuilt (workspace files preserved)`, `${boxEn} recreated`),
      );
    } catch (e) {
      toast.error(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy("");
    }
  };

  const executeRemove = async () => {
    setRemoveOpen(false);
    setBusy("remove");
    try {
      await api.removeSandboxContainer(scope, ownerID);
      await fetchInfo(false);
      toast.success(L(`${boxZh} container deleted (workspace files retained)`, `${boxEn} container removed`));
    } catch (e) {
      toast.error(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy("");
    }
  };
  return (
    <>
      <Popover open={open} onOpenChange={setOpen}>
        <PopoverTrigger asChild>
          <Button size="sm" variant="outline" className="h-7 gap-1.5 px-2 text-xs">
            <BoxIcon className="size-3.5" />
            <span className={`size-1.5 rounded-full ${dotClass}`} />
            <span className="hidden sm:inline">{stateLabel}</span>
          </Button>
        </PopoverTrigger>
        <PopoverContent align="end" className="w-96 space-y-3 text-xs">
          <PopoverHeader>
            <PopoverTitle className="flex items-center justify-between text-sm">
              <span className="flex items-center gap-1.5">
                <BoxIcon className="size-4" />
                {L(taskBound ? "task sandbox" : "Conversation isolation sandbox", taskBound ? "Task Sandbox" : "Chat Sandbox")}
              </span>
              <Badge variant={running ? "default" : "secondary"}>{info.state}</Badge>
            </PopoverTitle>
            <PopoverDescription className="text-xs">
              {taskBound
                ? L(
                    "When this dialog calls a command, script or browser, it actually runs in the sandbox container of the associated task and will not open another dialog container.",
                    "Commands, scripts, and browser tools in this chat run in the linked task sandbox, not a separate chat container.",
                  )
                : L(
                    "When this dialog calls a command, script or browser, it will be executed in this independent non-root container (automatically created on demand and automatically stopped when idle).",
                    "Commands, scripts, and browser tools in this chat run inside this isolated non-root container (created on demand).",
                  )}
            </PopoverDescription>
          </PopoverHeader>

          <div className="space-y-1.5 rounded-md border bg-muted/40 p-2.5 font-mono text-[11px]">
            <div className="flex justify-between gap-2">
              <span className="text-muted-foreground">
                {L(taskBound ? "Task" : "session", taskBound ? "Task" : "Session")}
              </span>
              <span className="truncate">{ownerID}</span>
            </div>
            <div className="flex justify-between gap-2">
              <span className="text-muted-foreground">{L("container", "Container")}</span>
              <span className="truncate">{info.short_id || "-"}</span>
            </div>
            <div className="flex justify-between gap-2">
              <span className="text-muted-foreground">{L("mirror", "Image")}</span>
              <span className="truncate" title={info.image}>
                {info.image}
              </span>
            </div>
            <div className="flex justify-between gap-2">
              <span className="text-muted-foreground">{L("network", "Network")}</span>
              <span className="truncate">{info.network || "-"}</span>
            </div>
            <div className="flex justify-between gap-2">
              <span className="text-muted-foreground">{L("active execution", "Active runs")}</span>
              <span>{info.active_runs}</span>
            </div>
            {running ? (
              <>
                <div className="flex justify-between gap-2">
                  <span className="text-muted-foreground">{L("Running time", "Uptime")}</span>
                  <span>{fmtUptime(info.started_at)}</span>
                </div>
                <div className="flex justify-between gap-2">
                  <span className="text-muted-foreground">CPU</span>
                  <span>{(info.cpu_percent ?? 0).toFixed(1)}%</span>
                </div>
                <div className="flex justify-between gap-2">
                  <span className="text-muted-foreground">{L("memory", "Memory")}</span>
                  <span>
                    {fmtBytes(info.mem_usage_bytes)}
                    {info.mem_limit_bytes ? ` / ${fmtBytes(info.mem_limit_bytes)}` : ""}
                  </span>
                </div>
                {info.pids_current != null ? (
                  <div className="flex justify-between gap-2">
                    <span className="text-muted-foreground">PIDs</span>
                    <span>{info.pids_current}</span>
                  </div>
                ) : null}
              </>
            ) : null}
            {info.error ? <p className="break-all text-destructive">{info.error}</p> : null}
          </div>

          <ContainerProxyControlSection scope={scope} ownerId={ownerID} open={open} />

          <div className="flex flex-wrap items-center gap-1.5">
            {!running ? (
              <Button
                size="sm"
                variant="default"
                className="h-7 flex-1 gap-1 text-xs"
                disabled={busy !== ""}
                onClick={() => void handleStart()}
              >
                <PlayIcon className="size-3.5" />
                {busy === "start" ? L("Starting…", "Starting…") : L("start", "Start")}
              </Button>
            ) : (
              <Button
                size="sm"
                variant="outline"
                className="h-7 flex-1 gap-1 text-xs"
                disabled={busy !== ""}
                onClick={() => void handleStop()}
              >
                <SquareIcon className="size-3.5" />
                {busy === "stop" ? L("Stopping…", "Stopping…") : L("stop", "Stop")}
              </Button>
            )}
            <Button
              size="sm"
              variant="outline"
              className="h-7 gap-1 text-xs"
              disabled={busy !== ""}
              onClick={() => {
                setClearWorkspace(false);
                setRecreateOpen(true);
              }}
            >
              <RotateCcwIcon className="size-3.5" />
              {busy === "recreate" ? L("Under reconstruction…", "Recreating…") : L("rebuild", "Recreate")}
            </Button>
            {exists ? (
              <Button
                size="icon-sm"
                variant="ghost"
                className="h-7 w-7 text-destructive hover:text-destructive"
                disabled={busy !== ""}
                onClick={() => setRemoveOpen(true)}
                title={L("Delete container", "Delete container")}
              >
                <Trash2Icon className="size-3.5" />
              </Button>
            ) : null}
            <Button
              size="icon-sm"
              variant="ghost"
              className="h-7 w-7"
              disabled={loading}
              onClick={() => void fetchInfo(true)}
              title={L("Refresh", "Refresh")}
            >
              <RefreshCwIcon className={`size-3.5 ${loading ? "animate-spin" : ""}`} />
            </Button>
          </div>

          <div className="flex items-center justify-between gap-2 border-t pt-2">
            {taskBound ? (
              <Link
                href={`/function/tasks/detail?id=${encodeURIComponent(ownerID)}`}
                className="inline-flex items-center gap-1 text-[11px] text-muted-foreground hover:text-foreground"
              >
                {L("View associated tasks", "Open task")}
                <ExternalLinkIcon className="size-3" />
              </Link>
            ) : (
              <span />
            )}
            <Link
              href="/system/sandbox"
              className="inline-flex items-center gap-1 text-[11px] text-muted-foreground hover:text-foreground"
            >
              {L("Go to Sandbox Container Management", "All Sandbox Containers")}
              <ExternalLinkIcon className="size-3" />
            </Link>
          </div>
        </PopoverContent>
      </Popover>

      <AlertDialog open={recreateOpen} onOpenChange={setRecreateOpen}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {L(
                taskBound ? "Rebuild the task sandbox container" : "Rebuild the conversation sandbox container",
                taskBound ? "Recreate Task Sandbox" : "Recreate Chat Sandbox",
              )}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {taskBound
                ? L(
                    "Are you sure to destroy the sandbox container of the associated task and recreate it according to the latest image and resource quota? This affects the task and does not open a new conversation container.",
                    "Replace the linked task's sandbox container with a fresh one? This affects that task.",
                  )
                : L(
                    "Are you sure you want to destroy the old container of the current session and recreate it with the latest image and resource quota?",
                    "Replace this chat's sandbox container with a fresh one using the latest image and limits?",
                  )}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <div className="flex items-start gap-2.5 rounded-md border bg-muted/30 p-3 text-xs">
            <Checkbox
              id="chat-sandbox-recreate-wipe"
              checked={clearWorkspace}
              onCheckedChange={(v) => setClearWorkspace(Boolean(v))}
              className="mt-0.5"
            />
            <Label htmlFor="chat-sandbox-recreate-wipe" className="block cursor-pointer space-y-0.5 font-normal">
              <div className="font-medium text-foreground">
                {L("Also clear the workspace files (/workspace)", "Also clear workspace files (/workspace)")}
              </div>
              <div className="text-muted-foreground">
                {taskBound
                  ? L(
                      "The task workspace is retained by default; when checked, the files under the task/workspace will be cleared, including existing screenshots and scripts.",
                      "Task files are kept by default. Check to wipe this task's /workspace, including screenshots and scripts.",
                    )
                  : L(
                      "By default, the files uploaded and generated by this conversation will be retained; if checked, all files under /workspace will be cleared.",
                      "Session files are preserved by default. Check to wipe /workspace.",
                    )}
              </div>
            </Label>
          </div>
          <AlertDialogFooter>
            <AlertDialogCancel>{L("Cancel", "Cancel")}</AlertDialogCancel>
            <AlertDialogAction onClick={() => void executeRecreate()}>
              {clearWorkspace ? L("Empty and rebuild", "Wipe & Recreate") : L("Confirm rebuild", "Recreate")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <AlertDialog open={removeOpen} onOpenChange={setRemoveOpen}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {L(
                taskBound ? "Delete task sandbox container" : "Delete conversation sandbox container",
                taskBound ? "Delete Task Sandbox" : "Delete Chat Sandbox",
              )}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {taskBound
                ? L(
                    "Are you sure you want to delete the sandbox container of the associated task? The task workspace file is retained and will be recreated the next time the command is executed.",
                    "Remove the linked task's sandbox container? Task workspace files will be preserved.",
                  )
                : L(
                    "Are you sure you want to delete the conversation's sandbox container? The host workspace file will be retained and will be automatically recreated when the tool is subsequently called.",
                    "Remove this chat's sandbox container? Host workspace files will be preserved.",
                  )}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{L("Cancel", "Cancel")}</AlertDialogCancel>
            <AlertDialogAction
              className="bg-destructive text-destructive-foreground hover:bg-destructive/90"
              onClick={() => void executeRemove()}
            >
              {L("Confirm deletion", "Delete")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  );
}
