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
import type { SandboxContainerInfo, Task } from "@/lib/types";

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

export function TaskSandboxControl({ task, onTaskUpdated }: { task: Task; onTaskUpdated: () => void }) {
  const { isEn } = useLiveTranslation();
  const L = (zh: string, en: string) => (isEn ? en : zh);

  const [open, setOpen] = React.useState(false);
  const [info, setInfo] = React.useState<SandboxContainerInfo | null>(null);
  const [loading, setLoading] = React.useState(false);
  const [busy, setBusy] = React.useState<"" | "start" | "stop" | "recreate" | "remove">("");
  const [recreateOpen, setRecreateOpen] = React.useState(false);
  const [clearWorkspace, setClearWorkspace] = React.useState(false);
  const [removeOpen, setRemoveOpen] = React.useState(false);

  const reqSeqRef = React.useRef(0);
  const taskRunning = task.status === "running" && !task.paused;

  const fetchInfo = React.useCallback(
    async (withStats: boolean, silent = false) => {
      const seq = ++reqSeqRef.current;
      if (!silent) setLoading(true);
      try {
        const res = await api.taskSandbox(task.id, withStats);
        if (seq === reqSeqRef.current) {
          setInfo(res);
        }
      } catch {
        // Ignore transient poll errors; detail popover lets user retry.
      } finally {
        if (seq === reqSeqRef.current && !silent) {
          setLoading(false);
        }
      }
    },
    [task.id],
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

  // Refresh when task execution state changes (starts container or triggers auto-stop).
  const prevTaskRunningRef = React.useRef(taskRunning);
  React.useEffect(() => {
    const prev = prevTaskRunningRef.current;
    prevTaskRunningRef.current = taskRunning;
    if (prev === taskRunning) return;
    void fetchInfo(open, true);
    if (prev && !taskRunning) {
      const followUp = window.setTimeout(() => void fetchInfo(open, true), 2000);
      return () => window.clearTimeout(followUp);
    }
  }, [taskRunning, open, fetchInfo]);

  // Poll while the task is running (every 2s until the container reports running,
  // then every 5s) or while the popover is open so live status stays in sync.
  const infoState = info?.state;
  React.useEffect(() => {
    if (infoState === "local") return;
    if (!taskRunning && !open) return;
    const intervalMs = taskRunning && infoState !== "running" ? 2000 : 5000;
    const timer = window.setInterval(() => {
      if (document.visibilityState === "visible") {
        void fetchInfo(open, true);
      }
    }, intervalMs);
    return () => window.clearInterval(timer);
  }, [taskRunning, open, infoState, fetchInfo]);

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
  else if (info.state === "missing") stateLabel = L("Sandbox not created", "Sandbox Not Created");
  else if (info.state === "error") stateLabel = L("Sandbox exception", "Sandbox Error");

  let dotClass = "bg-muted-foreground/50";
  if (running) dotClass = "bg-emerald-500";
  else if (info.state === "created") dotClass = "bg-amber-500";
  else if (info.state === "error") dotClass = "bg-red-500";

  const handleStart = async () => {
    setBusy("start");
    try {
      const res = await api.startTaskSandbox(task.id);
      reqSeqRef.current += 1;
      setInfo(res);
      toast.success(L("Sandbox container started", "Sandbox container started"));
    } catch (e) {
      toast.error(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy("");
    }
  };

  const handleStop = async () => {
    if (taskRunning) {
      const ok = window.confirm(
        L(
          "The current task is still running. Stopping the container will also suspend the task. Are you sure you want to continue?",
          "This task is running. Stopping its container will pause the task. Continue?",
        ),
      );
      if (!ok) return;
    }
    setBusy("stop");
    try {
      const res = await api.stopTaskSandbox(task.id, taskRunning);
      reqSeqRef.current += 1;
      setInfo(res);
      toast.success(L("Sandbox container stopped (memory released)", "Sandbox container stopped"));
      if (taskRunning) onTaskUpdated();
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
      const res = await api.recreateTaskSandbox(task.id, {
        pause_task: taskRunning,
        clear_workspace: wipe,
      });
      reqSeqRef.current += 1;
      setInfo(res);
      toast.success(
        wipe
          ? L("The sandbox container was rebuilt and the workspace was cleared", "Sandbox recreated with clean workspace")
          : L("Sandbox container rebuilt (workspace files preserved)", "Sandbox container recreated"),
      );
      if (taskRunning) onTaskUpdated();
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
      await api.removeSandboxContainer("task", task.id);
      await fetchInfo(false);
      toast.success(L("Sandbox container deleted (workspace files retained)", "Sandbox container removed"));
      if (taskRunning) onTaskUpdated();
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
                {L("Task isolation sandbox", "Task Sandbox")}
              </span>
              <Badge variant={running ? "default" : "secondary"}>{info.state}</Badge>
            </PopoverTitle>
            <PopoverDescription className="text-xs">
              {L(
                "All commands, scripts, and browsers for this task run within this isolated container.",
                "All commands, scripts, and browser actions for this task run inside this isolated container.",
              )}
            </PopoverDescription>
          </PopoverHeader>

          <div className="space-y-1.5 rounded-md border bg-muted/40 p-2.5 font-mono text-[11px]">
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
            {info.runtime ? (
              <div className="flex justify-between gap-2">
                <span className="text-muted-foreground">{L("runtime", "Runtime")}</span>
                <span>{info.runtime}</span>
              </div>
            ) : null}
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
            {info.error ? <p className="text-destructive break-all">{info.error}</p> : null}
          </div>

          <ContainerProxyControlSection scope="task" ownerId={task.id} open={open} onSaved={onTaskUpdated} />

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

          <div className="flex justify-end border-t pt-2">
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
            <AlertDialogTitle>{L("Rebuild the task sandbox container", "Recreate Task Sandbox")}</AlertDialogTitle>
            <AlertDialogDescription>
              {taskRunning
                ? L(
                    "Rebuilding a container will suspend the current task and destroy the old container, and then create and start it again based on the latest image and resource quota.",
                    "Recreating will pause the running task, destroy the old container, and start a fresh one with the latest image and limits.",
                  )
                : L(
                    "Are you sure you want to destroy the old container and recreate it with the latest image and resource quota?",
                    "Replace this sandbox container with a fresh one using the latest image and limits?",
                  )}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <div className="flex items-start gap-2.5 rounded-md border bg-muted/30 p-3 text-xs">
            <Checkbox
              id="task-sandbox-recreate-wipe"
              checked={clearWorkspace}
              onCheckedChange={(v) => setClearWorkspace(Boolean(v))}
              className="mt-0.5"
            />
            <Label htmlFor="task-sandbox-recreate-wipe" className="block cursor-pointer space-y-0.5 font-normal">
              <div className="font-medium text-foreground">
                {L("Also clear the workspace files (/workspace)", "Also clear workspace files (/workspace)")}
              </div>
              <div className="text-muted-foreground">
                {L(
                  "The task workspace files are retained by default; when checked, all products and scripts under /workspace will be cleared.",
                  "Workspace files are preserved by default. Check to wipe /workspace.",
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
            <AlertDialogTitle>{L("Delete task sandbox container", "Delete Task Sandbox")}</AlertDialogTitle>
            <AlertDialogDescription>
              {taskRunning
                ? L(
                    "The task is still running. Deleting the container will also suspend the task and remove the container (the workspace file will be retained and will be automatically rebuilt next time).",
                    "This task is running. Removing the container will pause the task (workspace files are preserved).",
                  )
                : L(
                    "Are you sure you want to delete the task's sandbox container? Host workspace files are retained and will be recreated as needed for subsequent executions.",
                    "Remove this task's sandbox container? Host workspace files will be preserved.",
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
