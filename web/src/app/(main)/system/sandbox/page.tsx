"use client";

import * as React from "react";

import Link from "next/link";

import {
  ActivityIcon,
  BoxIcon,
  CheckIcon,
  CopyIcon,
  CpuIcon,
  ExternalLinkIcon,
  HardDriveIcon,
  PlayIcon,
  RefreshCwIcon,
  RotateCcwIcon,
  SearchIcon,
  Settings2Icon,
  ShieldCheckIcon,
  ShieldAlertIcon,
  SquareIcon,
  TerminalIcon,
  Trash2Icon,
} from "lucide-react";
import { toast } from "sonner";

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
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Progress } from "@/components/ui/progress";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { useLiveTranslation } from "@/i18n/use-live-translation";
import { api } from "@/lib/api";
import type { SandboxContainerInfo, SandboxGlobalStatus } from "@/lib/types";

import { buildHostUpgradeCommands, resolveUpgradeTag } from "../../_components/docker-proxy-upgrade-dialog";

function fmtBytes(n?: number): string {
  if (!n || n <= 0) return "0 B";
  if (n >= 1 << 30) return `${(n / (1 << 30)).toFixed(2)} GiB`;
  if (n >= 1 << 20) return `${(n / (1 << 20)).toFixed(1)} MiB`;
  if (n >= 1 << 10) return `${(n / (1 << 10)).toFixed(1)} KiB`;
  return `${n} B`;
}

function ownerHref(c: SandboxContainerInfo): string | null {
  if (c.scope === "task" && c.owner_id) {
    return `/function/tasks/detail?id=${encodeURIComponent(c.owner_id)}`;
  }
  if (c.scope === "session" && c.owner_id) {
    const num = c.owner_id.startsWith("conv-") ? c.owner_id.slice(5) : c.owner_id;
    return num ? `/chat?c=${encodeURIComponent(num)}` : "/chat";
  }
  return null;
}

function fmtCreatedAt(iso?: string): string {
  if (!iso) return "-";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return d.toLocaleString(undefined, {
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
  });
}

export default function SandboxPage() {
  const { isEn } = useLiveTranslation();
  const L = (zh: string, en: string) => (isEn ? en : zh);

  const [status, setStatus] = React.useState<SandboxGlobalStatus | null>(null);
  const [loading, setLoading] = React.useState(false);
  const [autoRefresh, setAutoRefresh] = React.useState(true);
  const [saving, setSaving] = React.useState(false);
  const [pruning, setPruning] = React.useState(false);
  const [busyKey, setBusyKey] = React.useState<string>("");
  const [upgradeTag, setUpgradeTag] = React.useState("");
  const [copiedCmd, setCopiedCmd] = React.useState<"" | "git" | "sync">("");
  // Filters
  const [scopeFilter, setScopeFilter] = React.useState<"all" | "task" | "session">("all");
  const [stateFilter, setStateFilter] = React.useState<"all" | "running" | "stopped">("all");
  const [query, setQuery] = React.useState("");

  // Config form state
  const [image, setImage] = React.useState("");
  const [memoryMB, setMemoryMB] = React.useState("2048");
  const [cpus, setCpus] = React.useState("2");
  const [pidsLimit, setPidsLimit] = React.useState("256");
  const [shmSizeMB, setShmSizeMB] = React.useState("512");
  const [runtime, setRuntime] = React.useState("");
  const [autoStop, setAutoStop] = React.useState(true);
  const [idleMin, setIdleMin] = React.useState("20");
  const formDirtyRef = React.useRef(false);

  // Dialog states
  const [recreateTarget, setRecreateTarget] = React.useState<SandboxContainerInfo | null>(null);
  const [recreateClearWorkspace, setRecreateClearWorkspace] = React.useState(false);
  const [removeTarget, setRemoveTarget] = React.useState<SandboxContainerInfo | null>(null);
  const [stopTarget, setStopTarget] = React.useState<SandboxContainerInfo | null>(null);

  const applyStatus = React.useCallback((s: SandboxGlobalStatus, forceForm = false) => {
    setStatus(s);
    if (forceForm || !formDirtyRef.current) {
      setImage(s.image || "");
      setMemoryMB(String(s.memory_mb || 2048));
      setCpus(String(s.cpus || 2));
      setPidsLimit(String(s.pids_limit || 256));
      setShmSizeMB(String(s.shm_size_mb || 512));
      setRuntime(s.runtime || "");
      setAutoStop(s.auto_stop_on_complete !== false);
      setIdleMin(String(s.session_idle_minutes || 20));
    }
  }, []);

  const loadSeqRef = React.useRef(0);

  const load = React.useCallback(
    async (silent = false, forceForm = false, progressive = false) => {
      const seq = ++loadSeqRef.current;
      if (!silent) setLoading(true);
      try {
        // Fast path: fetch container list + cached stats immediately (~10ms) so
        // opening the page never blocks on Docker's ~1s live CPU sampling.
        const fast = await api.sandboxStatus(!progressive);
        if (seq !== loadSeqRef.current) return;
        applyStatus(fast, forceForm);
        if (!silent) setLoading(false);

        if (progressive && fast.enabled && fast.containers.some((c) => c.state === "running")) {
          void api
            .sandboxStatus(true)
            .then((fresh) => {
              if (seq === loadSeqRef.current) {
                applyStatus(fresh, false);
              }
            })
            .catch(() => {
              // ignore transient background stats hydration errors
            });
        }
      } catch (e) {
        if (seq === loadSeqRef.current && !silent) {
          toast.error(e instanceof Error ? e.message : String(e));
        }
      } finally {
        if (seq === loadSeqRef.current && !silent) setLoading(false);
      }
    },
    [applyStatus],
  );

  React.useEffect(() => {
    void load(false, true, true);
  }, [load]);

  React.useEffect(() => {
    api
      .version()
      .then((v) => {
        const resolved = resolveUpgradeTag(v.version);
        if (resolved) {
          setUpgradeTag(resolved);
        }
      })
      .catch(() => {
        // keep latest/main fallback
      });
  }, []);

  const { gitCommand: gitUpgradeCommand, syncCommand: syncUpgradeCommand } = React.useMemo(
    () => buildHostUpgradeCommands(upgradeTag),
    [upgradeTag],
  );

  const handleCopyUpgradeCommand = async (kind: "git" | "sync", cmd: string) => {
    try {
      await navigator.clipboard.writeText(cmd);
      setCopiedCmd(kind);
      toast.success(L("Upgrade command copied", "Upgrade command copied"));
      window.setTimeout(() => setCopiedCmd((prev) => (prev === kind ? "" : prev)), 2000);
    } catch {
      toast.error(L("Copy failed, please copy the command manually", "Copy failed, please copy manually"));
    }
  };

  React.useEffect(() => {
    if (!autoRefresh) return;
    const timer = window.setInterval(() => {
      if (document.visibilityState === "visible") {
        void load(true, false, false);
      }
    }, 8000);
    return () => window.clearInterval(timer);
  }, [autoRefresh, load]);

  const containers = status?.containers ?? [];
  const runningContainers = containers.filter((c) => c.state === "running");
  const stoppedContainers = containers.filter((c) => c.state !== "running");
  const totalMemUsage = runningContainers.reduce((acc, c) => acc + (c.mem_usage_bytes ?? 0), 0);
  const totalCpu = runningContainers.reduce((acc, c) => acc + (c.cpu_percent ?? 0), 0);
  const totalActiveRuns = containers.reduce((acc, c) => acc + (c.active_runs ?? 0), 0);

  const filtered = React.useMemo(() => {
    const q = query.trim().toLowerCase();
    return containers.filter((c) => {
      if (scopeFilter !== "all" && c.scope !== scopeFilter) return false;
      if (stateFilter === "running" && c.state !== "running") return false;
      if (stateFilter === "stopped" && c.state === "running") return false;
      if (q) {
        const hay =
          `${c.scope}:${c.owner_id} ${c.owner_title ?? ""} ${c.name} ${c.short_id ?? ""} ${c.image}`.toLowerCase();
        if (!hay.includes(q)) return false;
      }
      return true;
    });
  }, [containers, scopeFilter, stateFilter, query]);

  const containerKey = (c: SandboxContainerInfo) => `${c.scope}:${c.owner_id}`;

  const handleStart = async (c: SandboxContainerInfo) => {
    const key = containerKey(c);
    setBusyKey(key);
    try {
      await api.startSandboxContainer(c.scope, c.owner_id);
      toast.success(L(`Container ${key} started`, `Container ${key} started`));
      await load(true);
    } catch (e) {
      toast.error(e instanceof Error ? e.message : String(e));
    } finally {
      setBusyKey("");
    }
  };

  const executeStop = async (c: SandboxContainerInfo) => {
    const key = containerKey(c);
    setBusyKey(key);
    try {
      await api.stopSandboxContainer(c.scope, c.owner_id);
      toast.success(L(`Container ${key} stopped (memory released)`, `Container ${key} stopped`));
      await load(true);
    } catch (e) {
      toast.error(e instanceof Error ? e.message : String(e));
    } finally {
      setBusyKey("");
    }
  };

  const handleStopClick = (c: SandboxContainerInfo) => {
    if (c.task_running) {
      setStopTarget(c);
    } else {
      void executeStop(c);
    }
  };

  const executeRecreate = async () => {
    if (!recreateTarget) return;
    const c = recreateTarget;
    const clearWs = recreateClearWorkspace;
    setRecreateTarget(null);
    setRecreateClearWorkspace(false);
    const key = containerKey(c);
    setBusyKey(key);
    try {
      await api.recreateSandboxContainer(c.scope, c.owner_id, {
        pause_task: Boolean(c.task_running),
        clear_workspace: clearWs,
      });
      toast.success(
        clearWs
          ? L(`Container ${key} was rebuilt and the workspace was cleared`, `Container ${key} recreated with clean workspace`)
          : L(`Container ${key} rebuilt (workspace files preserved)`, `Container ${key} recreated`),
      );
      await load(true);
    } catch (e) {
      toast.error(e instanceof Error ? e.message : String(e));
    } finally {
      setBusyKey("");
    }
  };

  const executeRemove = async () => {
    if (!removeTarget) return;
    const c = removeTarget;
    setRemoveTarget(null);
    const key = containerKey(c);
    setBusyKey(key);
    try {
      await api.removeSandboxContainer(c.scope, c.owner_id);
      toast.success(L(`Container ${key} deleted`, `Container ${key} removed`));
      await load(true);
    } catch (e) {
      toast.error(e instanceof Error ? e.message : String(e));
    } finally {
      setBusyKey("");
    }
  };

  const handlePrune = async () => {
    setPruning(true);
    try {
      const r = await api.pruneSandboxContainers();
      toast.success(L(`${r.removed} stopped sandbox containers cleaned`, `Removed ${r.removed} stopped sandbox container(s)`));
      await load(true);
    } catch (e) {
      toast.error(e instanceof Error ? e.message : String(e));
    } finally {
      setPruning(false);
    }
  };

  const handleSaveSettings = async () => {
    setSaving(true);
    try {
      const updated = await api.updateSandboxSettings({
        image: image.trim(),
        memory_mb: Number(memoryMB) || 2048,
        cpus: Number(cpus) || 2,
        pids_limit: Number(pidsLimit) || 256,
        shm_size_mb: Number(shmSizeMB) || 512,
        runtime: runtime.trim(),
        auto_stop_on_complete: autoStop,
        session_idle_minutes: Number(idleMin) || 20,
      });
      formDirtyRef.current = false;
      applyStatus(updated, true);
      toast.success(L("Sandbox configuration saved (effective for newly created or rebuilt containers)", "Sandbox settings saved"));
    } catch (e) {
      toast.error(e instanceof Error ? e.message : String(e));
    } finally {
      setSaving(false);
    }
  };

  const scopeBadge = (scope: string) => {
    if (scope === "task") return <Badge variant="outline">{L("Task", "Task")}</Badge>;
    if (scope === "session") return <Badge variant="secondary">{L("dialogue", "Chat")}</Badge>;
    return <Badge variant="secondary">{scope}</Badge>;
  };

  return (
    <div className="flex min-w-0 w-full flex-1 flex-col gap-4 md:gap-6">
      {/* Header */}
      <div className="flex min-w-0 flex-wrap items-start justify-between gap-3">
        <div className="min-w-0 space-y-1">
          <div className="flex flex-wrap items-center gap-2">
            <h1 className="flex items-center gap-2 font-semibold text-xl tracking-tight">
              <BoxIcon className="size-5" />
              {L("sandbox container", "Sandbox Containers")}
            </h1>
            {status ? (
              <Badge variant={status.enabled ? (status.available ? "default" : "destructive") : "secondary"}>
                {status.enabled
                  ? status.available
                    ? `Docker · ${status.runtime || "runc"}`
                    : L("Docker is not available", "Docker Unavailable")
                  : L("local mode", "Local Mode")}
              </Badge>
            ) : (
              <Badge variant="secondary">{L("Loading…", "Loading…")}</Badge>
            )}
          </div>
          <p className="text-muted-foreground text-sm">
            {!status
              ? L("Reading sandbox running status and managed containers...", "Loading sandbox status and managed containers…")
              : status.enabled
                ? L(
                    `Unified management of the life cycle and resource usage of isolated containers for all tasks and conversations (isolated network: ${status.network}, inter-container interoperability disabled).`,
                    `Manage lifecycle and resource usage for isolated task and chat containers (network: ${status.network}, ICC disabled).`,
                  )
                : L(
                    "It is currently in local execution mode. Please press the command below to upgrade to the sandbox isolation version on the host to enable task and session-level container isolation.",
                    "Running in local execution mode. Use the host command below to upgrade to the Docker sandbox edition.",
                  )}
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          {status?.enabled ? (
            <>
              <div className="flex items-center gap-1.5 rounded-md border px-2.5 py-1.5 text-xs">
                <Switch id="sandbox-auto-refresh" checked={autoRefresh} onCheckedChange={setAutoRefresh} />
                <Label
                  htmlFor="sandbox-auto-refresh"
                  className="cursor-pointer font-normal text-muted-foreground text-xs"
                >
                  {L("Auto refresh", "Auto-refresh")}
                </Label>
              </div>
              <Button
                size="sm"
                variant="outline"
                disabled={pruning || stoppedContainers.length === 0}
                onClick={() => void handlePrune()}
              >
                <Trash2Icon className="mr-1.5 size-3.5" />
                {pruning
                  ? L("Cleaning up…", "Pruning…")
                  : L(`Cleanup stopped (${stoppedContainers.length})`, `Prune Stopped (${stoppedContainers.length})`)}
              </Button>
            </>
          ) : null}
          <Button size="sm" variant="outline" disabled={loading} onClick={() => void load(false, false, true)}>
            <RefreshCwIcon className={`mr-1.5 size-3.5 ${loading ? "animate-spin" : ""}`} />
            {L("Refresh", "Refresh")}
          </Button>
        </div>
      </div>

      {status?.error ? (
        <div className="rounded-lg border border-destructive/40 bg-destructive/10 px-4 py-3 text-sm text-destructive">
          {status.error}
        </div>
      ) : null}

      {status && !status.enabled ? (
        <Card className="border-amber-500/40 bg-amber-500/5">
          <CardHeader className="pb-3">
            <CardTitle className="flex items-center gap-2 text-base">
              <ShieldCheckIcon className="size-4 text-amber-600 dark:text-amber-400" />
              {L("Upgrade to sandbox isolation version (Sandbox)", "Upgrade to Sandbox Edition")}
            </CardTitle>
            <CardDescription>
              {L(
                "The \"one-click update\" on the page only replaces the artex main control program in the container, and will not automatically pull up docker-socket-proxy, artex-gateway transparent gateway and independent sandbox containers. Please execute the following command in the original deployment directory of the host to complete the switch:",
                "In-app updates only replace the artex binary inside the container and cannot start docker-socket-proxy, artex-gateway, or isolated sandbox containers. Run the following commands on the host in your deployment directory to switch:",
              )}
            </CardDescription>
          </CardHeader>
          <CardContent className="space-y-3.5">
            <div className="space-y-1.5">
              <p className="font-medium text-foreground text-xs">
                {L("Method 1: git clone deployment directory", "Option 1: Git clone deployment")}
              </p>
              <div className="flex items-start justify-between gap-3 rounded-md border bg-background px-3.5 py-2.5">
                <div className="flex min-w-0 items-start gap-2.5">
                  <TerminalIcon className="mt-0.5 size-4 shrink-0 text-muted-foreground" />
                  <pre className="overflow-x-auto font-mono text-foreground text-xs leading-relaxed">
                    <code>{gitUpgradeCommand}</code>
                  </pre>
                </div>
                <Button
                  size="sm"
                  variant="outline"
                  className="h-7 shrink-0 gap-1.5 px-2.5 text-xs"
                  onClick={() => void handleCopyUpgradeCommand("git", gitUpgradeCommand)}
                >
                  {copiedCmd === "git" ? (
                    <CheckIcon className="size-3.5 text-emerald-500" />
                  ) : (
                    <CopyIcon className="size-3.5" />
                  )}
                  {copiedCmd === "git" ? L("Copied", "Copied") : L("copy command", "Copy")}
                </Button>
              </div>
            </div>

            <div className="space-y-1.5">
              <p className="font-medium text-foreground text-xs">
                {L(
                  "Method 2: Non-git deployment directory (only docker-compose.yml and .env, automatically back up and synchronize new version of orchestration and scripts)",
                  "Option 2: Non-Git deployment (backs up docker-compose.yml and syncs latest compose & scripts)",
                )}
              </p>
              <div className="flex items-start justify-between gap-3 rounded-md border bg-background px-3.5 py-2.5">
                <div className="flex min-w-0 items-start gap-2.5">
                  <TerminalIcon className="mt-0.5 size-4 shrink-0 text-muted-foreground" />
                  <pre className="overflow-x-auto font-mono text-foreground text-xs leading-relaxed">
                    <code>{syncUpgradeCommand}</code>
                  </pre>
                </div>
                <Button
                  size="sm"
                  variant="outline"
                  className="h-7 shrink-0 gap-1.5 px-2.5 text-xs"
                  onClick={() => void handleCopyUpgradeCommand("sync", syncUpgradeCommand)}
                >
                  {copiedCmd === "sync" ? (
                    <CheckIcon className="size-3.5 text-emerald-500" />
                  ) : (
                    <CopyIcon className="size-3.5" />
                  )}
                  {copiedCmd === "sync" ? L("Copied", "Copied") : L("copy command", "Copy")}
                </Button>
              </div>
            </div>

            <p className="text-muted-foreground text-xs leading-relaxed">
              {L(
                "The upgrade will retain the original PostgreSQL data, ./data and ./skills, and start 4 service containers (postgres, docker-socket-proxy, artex, artex-gateway). After switching, you cannot roll back but it will significantly improve operational security; refresh this page after completion to enter Docker sandbox mode.",
                "Preserves PostgreSQL data, ./data, and ./skills, and starts 4 services (postgres, docker-socket-proxy, artex, artex-gateway). This switch is irreversible but significantly improves isolation security; refresh this page after upgrading.",
              )}
            </p>
          </CardContent>
        </Card>
      ) : null}

      {status?.docker_proxy_needs_upgrade ? (
        <Card className="border-amber-500/40 bg-amber-500/5">
          <CardHeader className="pb-3">
            <CardTitle className="flex items-center gap-2 text-base text-amber-700 dark:text-amber-400">
              <ShieldAlertIcon className="size-4" />
              {L("Security upgrade needs to be completed on the host machine (Docker agent hardening)", "Host Security Upgrade Required (Docker Proxy Hardening)")}
            </CardTitle>
            <CardDescription>
              {L(
                "The old version of docker-socket-proxy without authentication is currently still used. Please execute any of the following commands in the host deployment directory to switch to the built-in authentication least privilege agent and automatically write the firewall isolation rules; this prompt will disappear automatically after the execution is completed:",
                "Still running the legacy unauthenticated docker-socket-proxy. Run one of the commands below on the host to switch to the built-in authenticating least-privilege proxy and apply firewall isolation — this notice disappears automatically once done:",
              )}
            </CardDescription>
          </CardHeader>
          <CardContent className="space-y-3.5">
            <div className="space-y-1.5">
              <p className="font-medium text-foreground text-xs">
                {L("Method 1: git clone deployment directory", "Option 1: Git clone deployment")}
              </p>
              <div className="flex items-start justify-between gap-3 rounded-md border bg-background px-3.5 py-2.5">
                <div className="flex min-w-0 items-start gap-2.5">
                  <TerminalIcon className="mt-0.5 size-4 shrink-0 text-muted-foreground" />
                  <pre className="overflow-x-auto font-mono text-foreground text-xs leading-relaxed">
                    <code>{gitUpgradeCommand}</code>
                  </pre>
                </div>
                <Button
                  size="sm"
                  variant="outline"
                  className="h-7 shrink-0 gap-1.5 px-2.5 text-xs"
                  onClick={() => void handleCopyUpgradeCommand("git", gitUpgradeCommand)}
                >
                  {copiedCmd === "git" ? (
                    <CheckIcon className="size-3.5 text-emerald-500" />
                  ) : (
                    <CopyIcon className="size-3.5" />
                  )}
                  {copiedCmd === "git" ? L("Copied", "Copied") : L("copy command", "Copy")}
                </Button>
              </div>
            </div>

            <div className="space-y-1.5">
              <p className="font-medium text-foreground text-xs">
                {L(
                  "Method 2: Non-git deployment directory (automatically back up and synchronize new versions of arrangements and scripts)",
                  "Option 2: Non-Git deployment (backs up docker-compose.yml and syncs latest compose & scripts)",
                )}
              </p>
              <div className="flex items-start justify-between gap-3 rounded-md border bg-background px-3.5 py-2.5">
                <div className="flex min-w-0 items-start gap-2.5">
                  <TerminalIcon className="mt-0.5 size-4 shrink-0 text-muted-foreground" />
                  <pre className="overflow-x-auto font-mono text-foreground text-xs leading-relaxed">
                    <code>{syncUpgradeCommand}</code>
                  </pre>
                </div>
                <Button
                  size="sm"
                  variant="outline"
                  className="h-7 shrink-0 gap-1.5 px-2.5 text-xs"
                  onClick={() => void handleCopyUpgradeCommand("sync", syncUpgradeCommand)}
                >
                  {copiedCmd === "sync" ? (
                    <CheckIcon className="size-3.5 text-emerald-500" />
                  ) : (
                    <CopyIcon className="size-3.5" />
                  )}
                  {copiedCmd === "sync" ? L("Copied", "Copied") : L("copy command", "Copy")}
                </Button>
              </div>
            </div>
          </CardContent>
        </Card>
      ) : null}

      {/* Summary KPI cards */}
      {status?.enabled ? (
        <div className="grid min-w-0 grid-cols-2 gap-3 lg:grid-cols-4">
          <Card className="min-w-0">
            <CardHeader className="pb-2">
              <CardDescription className="flex items-center gap-1.5 text-xs">
                <ActivityIcon className="size-3.5 shrink-0 text-emerald-500" />
                <span className="truncate">{L("Running container", "Running Containers")}</span>
              </CardDescription>
              <CardTitle className="text-2xl tabular-nums">
                {runningContainers.length}
                <span className="ml-1.5 font-normal text-muted-foreground text-sm">/ {containers.length}</span>
              </CardTitle>
            </CardHeader>
          </Card>

          <Card className="min-w-0">
            <CardHeader className="pb-2">
              <CardDescription className="flex items-center gap-1.5 text-xs">
                <SquareIcon className="size-3.5 shrink-0 text-muted-foreground" />
                <span className="truncate">{L("Stopped (memory released)", "Stopped (Memory Freed)")}</span>
              </CardDescription>
              <CardTitle className="text-2xl tabular-nums">{stoppedContainers.length}</CardTitle>
            </CardHeader>
          </Card>

          <Card className="min-w-0">
            <CardHeader className="pb-2">
              <CardDescription className="flex items-center gap-1.5 text-xs">
                <HardDriveIcon className="size-3.5 shrink-0 text-blue-500" />
                <span className="truncate">{L("Total memory of running container", "Active Memory Usage")}</span>
              </CardDescription>
              <CardTitle className="text-2xl tabular-nums">{fmtBytes(totalMemUsage)}</CardTitle>
              <div className="truncate text-[11px] text-muted-foreground">
                {L(`Maximum limit for single container ${status.memory_mb} MiB`, `Cap ${status.memory_mb} MiB / container`)}
              </div>
            </CardHeader>
          </Card>

          <Card className="min-w-0">
            <CardHeader className="pb-2">
              <CardDescription className="flex items-center gap-1.5 text-xs">
                <CpuIcon className="size-3.5 shrink-0 text-amber-500" />
                <span className="truncate">{L("Total CPU/Active Executions", "Total CPU / Active Runs")}</span>
              </CardDescription>
              <CardTitle className="text-2xl tabular-nums">{totalCpu.toFixed(1)}%</CardTitle>
              <div className="truncate text-[11px] text-muted-foreground">
                {L(`Active execution ${totalActiveRuns}`, `${totalActiveRuns} active run(s)`)}
              </div>
            </CardHeader>
          </Card>
        </div>
      ) : null}

      {status?.enabled ? (
        <Tabs defaultValue="containers" className="min-w-0 w-full space-y-4">
          <TabsList>
            <TabsTrigger value="containers" className="gap-1.5">
              <BoxIcon className="size-3.5" />
              {L(`Managed container (${containers.length})`, `Containers (${containers.length})`)}
            </TabsTrigger>
            <TabsTrigger value="settings" className="gap-1.5">
              <Settings2Icon className="size-3.5" />
              {L("Global quotas and policies", "Limits & Policy")}
            </TabsTrigger>
          </TabsList>

          {/* Tab 1: Container Lifecycle Management */}
          <TabsContent value="containers" className="min-w-0 space-y-3">
            <div className="flex flex-wrap items-center gap-2">
              <div className="relative min-w-[220px] flex-1">
                <Input
                  value={query}
                  onChange={(e) => setQuery(e.target.value)}
                  placeholder={L(
                    "Search for task name, ownership ID, container ID or image…",
                    "Search task title, owner ID, container ID, or image…",
                  )}
                  className="h-8 pl-8 text-xs"
                />
              </div>
              <Select value={scopeFilter} onValueChange={(v) => setScopeFilter(v as "all" | "task" | "session")}>
                <SelectTrigger className="h-8 w-32 text-xs">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="all">{L("All types", "All Scopes")}</SelectItem>
                  <SelectItem value="task">{L("task container only", "Tasks Only")}</SelectItem>
                  <SelectItem value="session">{L("Conversation container only", "Chats Only")}</SelectItem>
                </SelectContent>
              </Select>
              <Select value={stateFilter} onValueChange={(v) => setStateFilter(v as "all" | "running" | "stopped")}>
                <SelectTrigger className="h-8 w-32 text-xs">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="all">{L("All status", "All States")}</SelectItem>
                  <SelectItem value="running">{L("Running", "Running")}</SelectItem>
                  <SelectItem value="stopped">{L("Stopped", "Stopped")}</SelectItem>
                </SelectContent>
              </Select>
            </div>

            <div className="min-w-0 w-full overflow-x-auto rounded-lg border bg-card">
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>{L("Ownership and Containers", "Owner & Container")}</TableHead>
                    <TableHead>{L("status and duration", "State & Uptime")}</TableHead>
                    <TableHead className="min-w-[160px]">{L("real-time resources", "Resources")}</TableHead>
                    <TableHead>{L("Image and creation time", "Image & Created")}</TableHead>
                    <TableHead className="text-right">{L("life cycle operations", "Lifecycle")}</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {filtered.length === 0 ? (
                    <TableRow>
                      <TableCell colSpan={5} className="py-10 text-center text-sm text-muted-foreground">
                        {containers.length === 0
                          ? L(
                              "There is currently no sandbox container (it will be automatically created on demand when a task or conversation executes a command/script/browser)",
                              "No sandbox containers yet (created on demand when tasks or chats execute tools)",
                            )
                          : L("There are no containers matching the current filter criteria", "No containers match the current filter")}
                      </TableCell>
                    </TableRow>
                  ) : (
                    filtered.map((c) => {
                      const running = c.state === "running";
                      const key = containerKey(c);
                      const isBusy = busyKey === key;
                      const href = ownerHref(c);
                      const memLimit = c.mem_limit_bytes || (status.memory_mb ? status.memory_mb * 1024 * 1024 : 0);
                      const memPct =
                        running && memLimit > 0
                          ? Math.min(100, Math.round(((c.mem_usage_bytes ?? 0) / memLimit) * 100))
                          : 0;
                      return (
                        <TableRow key={c.container_id || c.name}>
                          <TableCell>
                            <div className="space-y-1">
                              <div className="flex items-center gap-1.5">
                                {scopeBadge(c.scope)}
                                {href ? (
                                  <Link
                                    href={href}
                                    className="inline-flex items-center gap-1 font-mono text-xs font-medium hover:underline"
                                  >
                                    {c.scope === "task" ? `#${c.owner_id}` : c.owner_id}
                                    <ExternalLinkIcon className="size-3 text-muted-foreground" />
                                  </Link>
                                ) : (
                                  <span className="font-mono text-xs font-medium">{c.owner_id}</span>
                                )}
                                {c.task_running ? (
                                  <Badge variant="default" className="h-4 px-1.5 text-[10px]">
                                    {L("Task running", "Task Active")}
                                  </Badge>
                                ) : null}
                              </div>
                              {c.owner_title ? (
                                <div
                                  className="max-w-[200px] truncate text-xs text-muted-foreground"
                                  title={c.owner_title}
                                >
                                  {c.owner_title}
                                </div>
                              ) : null}
                              <div
                                className="max-w-[200px] truncate font-mono text-[11px] text-muted-foreground"
                                title={c.name}
                              >
                                {c.short_id || "-"} · {c.name}
                              </div>
                            </div>
                          </TableCell>

                          <TableCell>
                            <div className="space-y-1">
                              <div className="flex items-center gap-1.5">
                                <span
                                  className={`size-2 rounded-full ${
                                    running
                                      ? "bg-emerald-500"
                                      : c.state === "error"
                                        ? "bg-red-500"
                                        : "bg-muted-foreground/50"
                                  }`}
                                />
                                <Badge variant={running ? "default" : "secondary"} className="text-[11px]">
                                  {running ? L("Running", "running") : c.state}
                                </Badge>
                              </div>
                              <div className="text-[11px] text-muted-foreground">{c.status_text || c.state}</div>
                              <div className="font-mono text-[11px] text-muted-foreground">
                                {L("active execution", "active")}={c.active_runs}
                              </div>
                            </div>
                          </TableCell>

                          <TableCell>
                            {running ? (
                              <div className="space-y-1.5 font-mono text-[11px]">
                                <div className="flex items-center justify-between gap-2">
                                  <span className="text-muted-foreground">CPU</span>
                                  <span>{(c.cpu_percent ?? 0).toFixed(1)}%</span>
                                </div>
                                <div className="space-y-1">
                                  <div className="flex items-center justify-between gap-2">
                                    <span className="text-muted-foreground">MEM</span>
                                    <span>
                                      {fmtBytes(c.mem_usage_bytes)} / {fmtBytes(memLimit)}
                                    </span>
                                  </div>
                                  <Progress value={memPct} className="h-1.5" />
                                </div>
                                {c.pids_current != null ? (
                                  <div className="flex items-center justify-between gap-2 text-muted-foreground">
                                    <span>PIDs</span>
                                    <span>
                                      {c.pids_current} / {status.pids_limit}
                                    </span>
                                  </div>
                                ) : null}
                              </div>
                            ) : (
                              <span className="text-xs text-muted-foreground">
                                {L("Released (container is not running)", "Freed (stopped)")}
                              </span>
                            )}
                          </TableCell>

                          <TableCell>
                            <div className="space-y-1 font-mono text-[11px]">
                              <div className="max-w-[180px] truncate" title={c.image}>
                                {c.image}
                              </div>
                              <div className="text-muted-foreground">{fmtCreatedAt(c.created_at)}</div>
                            </div>
                          </TableCell>

                          <TableCell className="text-right">
                            <div className="flex flex-wrap items-center justify-end gap-1.5">
                              {!running ? (
                                <Button
                                  size="sm"
                                  variant="default"
                                  className="h-7 gap-1 px-2.5 text-xs"
                                  disabled={isBusy}
                                  onClick={() => void handleStart(c)}
                                >
                                  <PlayIcon className="size-3" />
                                  {L("start", "Start")}
                                </Button>
                              ) : (
                                <Button
                                  size="sm"
                                  variant="outline"
                                  className="h-7 gap-1 px-2.5 text-xs"
                                  disabled={isBusy}
                                  onClick={() => handleStopClick(c)}
                                >
                                  <SquareIcon className="size-3" />
                                  {L("stop", "Stop")}
                                </Button>
                              )}
                              <Button
                                size="sm"
                                variant="outline"
                                className="h-7 gap-1 px-2.5 text-xs"
                                disabled={isBusy}
                                onClick={() => {
                                  setRecreateClearWorkspace(false);
                                  setRecreateTarget(c);
                                }}
                              >
                                <RotateCcwIcon className="size-3" />
                                {L("rebuild", "Recreate")}
                              </Button>
                              <Button
                                size="icon-sm"
                                variant="ghost"
                                className="h-7 w-7 text-destructive hover:text-destructive"
                                disabled={isBusy}
                                onClick={() => setRemoveTarget(c)}
                                title={L("Delete container", "Delete container")}
                              >
                                <Trash2Icon className="size-3.5" />
                              </Button>
                            </div>
                          </TableCell>
                        </TableRow>
                      );
                    })
                  )}
                </TableBody>
              </Table>
            </div>
          </TabsContent>

          {/* Tab 2: Global Sandbox Settings */}
          <TabsContent value="settings">
            <Card>
              <CardHeader>
                <CardTitle className="text-base">
                  {L("Default image, resource quota and automatic shutdown policy", "Default Image, Limits & Auto-Stop Policy")}
                </CardTitle>
                <CardDescription>
                  {L(
                    "After saving, it will be persisted to the database and take effect on newly created or manually \"rebuilt\" containers.",
                    "Persisted to the database and applied to newly created or recreated containers.",
                  )}
                </CardDescription>
              </CardHeader>
              <CardContent className="space-y-4">
                <div className="grid grid-cols-1 gap-3 md:grid-cols-3">
                  <div className="space-y-1">
                    <Label className="text-xs">{L("Sandbox tool image", "Sandbox Image")}</Label>
                    <Input
                      value={image}
                      onChange={(e) => {
                        formDirtyRef.current = true;
                        setImage(e.target.value);
                      }}
                      placeholder="ruoji6/artex-sandbox:latest"
                    />
                  </div>
                  <div className="space-y-1">
                    <Label className="text-xs">{L("Single container memory limit (MiB)", "Memory Limit (MiB)")}</Label>
                    <Input
                      type="number"
                      min={256}
                      value={memoryMB}
                      onChange={(e) => {
                        formDirtyRef.current = true;
                        setMemoryMB(e.target.value);
                      }}
                    />
                  </div>
                  <div className="space-y-1">
                    <Label className="text-xs">{L("Number of CPU cores in a single container", "CPU Cores")}</Label>
                    <Input
                      type="number"
                      step="0.5"
                      min={0.25}
                      value={cpus}
                      onChange={(e) => {
                        formDirtyRef.current = true;
                        setCpus(e.target.value);
                      }}
                    />
                  </div>
                  <div className="space-y-1">
                    <Label className="text-xs">{L("Maximum number of processes (PIDs)", "PIDs Limit")}</Label>
                    <Input
                      type="number"
                      min={32}
                      value={pidsLimit}
                      onChange={(e) => {
                        formDirtyRef.current = true;
                        setPidsLimit(e.target.value);
                      }}
                    />
                  </div>
                  <div className="space-y-1">
                    <Label className="text-xs">{L("Shared memory /dev/shm (MiB)", "Shared Memory (MiB)")}</Label>
                    <Input
                      type="number"
                      min={64}
                      value={shmSizeMB}
                      onChange={(e) => {
                        formDirtyRef.current = true;
                        setShmSizeMB(e.target.value);
                      }}
                    />
                  </div>
                  <div className="space-y-1">
                    <Label className="text-xs">
                      {L("Container runtime (leave blank to default to runc / fill in runsc)", "Runtime (blank=runc, or runsc)")}
                    </Label>
                    <Input
                      value={runtime}
                      onChange={(e) => {
                        formDirtyRef.current = true;
                        setRuntime(e.target.value);
                      }}
                      placeholder="runc / runsc"
                    />
                  </div>
                </div>

                <div className="flex flex-wrap items-center justify-between gap-3 rounded-md border bg-muted/30 px-3 py-2.5">
                  <div className="flex items-center gap-3">
                    <Switch
                      checked={autoStop}
                      onCheckedChange={(v) => {
                        formDirtyRef.current = true;
                        setAutoStop(v);
                      }}
                    />
                    <div>
                      <div className="text-xs font-medium">
                        {L("Automatically stop the container after the task ends or is paused", "Auto-stop container on task finish or pause")}
                      </div>
                      <div className="text-[11px] text-muted-foreground">
                        {L(
                          "Release memory and CPU, retain workspace files, and automatically restart in seconds when resuming tasks.",
                          "Frees RAM and CPU while keeping workspace files for fast resume.",
                        )}
                      </div>
                    </div>
                  </div>
                  <div className="flex items-center gap-2">
                    <Label className="text-xs text-muted-foreground">
                      {L("Conversation idle downtime (minutes)", "Chat idle stop (min)")}
                    </Label>
                    <Input
                      className="h-8 w-20"
                      type="number"
                      min={1}
                      value={idleMin}
                      onChange={(e) => {
                        formDirtyRef.current = true;
                        setIdleMin(e.target.value);
                      }}
                    />
                    <Button size="sm" disabled={saving} onClick={() => void handleSaveSettings()}>
                      {saving ? L("Saving…", "Saving…") : L("Save configuration", "Save")}
                    </Button>
                  </div>
                </div>
              </CardContent>
            </Card>
          </TabsContent>
        </Tabs>
      ) : null}

      {/* Stop Running Task Container Dialog */}
      <AlertDialog open={Boolean(stopTarget)} onOpenChange={(o) => !o && setStopTarget(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {L("Confirm to stop the sandbox container running the task?", "Stop container for a running task?")}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {stopTarget
                ? L(
                    `Task #${stopTarget.owner_id} is currently running, stopping container ${stopTarget.short_id || stopTarget.name} will also pause the task. Workspace files are retained.`,
                    `Task #${stopTarget.owner_id} is currently running. Stopping container ${stopTarget.short_id || stopTarget.name} will pause the task. Workspace files will be kept.`,
                  )
                : null}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{L("Cancel", "Cancel")}</AlertDialogCancel>
            <AlertDialogAction
              onClick={() => {
                if (stopTarget) {
                  const target = stopTarget;
                  setStopTarget(null);
                  void executeStop(target);
                }
              }}
            >
              {L("Pause tasks and stop containers", "Pause Task & Stop")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      {/* Recreate Container Dialog */}
      <AlertDialog open={Boolean(recreateTarget)} onOpenChange={(o) => !o && setRecreateTarget(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{L("Rebuild the sandbox container", "Recreate Sandbox Container")}</AlertDialogTitle>
            <AlertDialogDescription>
              {recreateTarget
                ? recreateTarget.task_running
                  ? L(
                      `Task #${recreateTarget.owner_id} will be paused, the old container destroyed and recreated with the latest image and quota.`,
                      `This will pause task #${recreateTarget.owner_id}, destroy the old container, and create a fresh one with the latest image and limits.`,
                    )
                  : L(
                      `Container ${recreateTarget.scope}:${recreateTarget.owner_id} will be destroyed and re-created with the latest image and quota for startup.`,
                      `This will destroy container ${recreateTarget.scope}:${recreateTarget.owner_id} and start a fresh one with the latest image and limits.`,
                    )
                : null}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <div className="flex items-start gap-2.5 rounded-md border bg-muted/30 p-3 text-xs">
            <Checkbox
              id="sandbox-recreate-wipe"
              checked={recreateClearWorkspace}
              onCheckedChange={(v) => setRecreateClearWorkspace(Boolean(v))}
              className="mt-0.5"
            />
            <Label htmlFor="sandbox-recreate-wipe" className="block cursor-pointer space-y-0.5 font-normal">
              <div className="font-medium text-foreground">
                {L("Also clear the workspace files (/workspace)", "Also clear workspace files (/workspace)")}
              </div>
              <div className="text-muted-foreground">
                {L(
                  "Workspace scripts, screenshots, and attachments are retained by default; if you suspect that the environment is contaminated, you can check to clear it completely.",
                  "Workspace files are kept by default. Check this to wipe all files inside /workspace.",
                )}
              </div>
            </Label>
          </div>
          <AlertDialogFooter>
            <AlertDialogCancel>{L("Cancel", "Cancel")}</AlertDialogCancel>
            <AlertDialogAction onClick={() => void executeRecreate()}>
              {recreateClearWorkspace ? L("Empty and rebuild", "Wipe & Recreate") : L("Confirm rebuild", "Recreate")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      {/* Delete Container Dialog */}
      <AlertDialog open={Boolean(removeTarget)} onOpenChange={(o) => !o && setRemoveTarget(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{L("Delete sandbox container", "Delete Sandbox Container")}</AlertDialogTitle>
            <AlertDialogDescription>
              {removeTarget
                ? removeTarget.task_running
                  ? L(
                      `Task #${removeTarget.owner_id} is running. Deleting the container will also suspend the task and destroy the container layer (the host workspace directory is retained, and a new container will be automatically created the next time it is executed).`,
                      `Task #${removeTarget.owner_id} is running. Deleting will pause the task and remove the container (host workspace files are preserved).`,
                    )
                  : L(
                      `Are you sure you want to completely delete container ${removeTarget.scope}:${removeTarget.owner_id} (${removeTarget.short_id || removeTarget.name})? Host workspace files are retained and will be recreated as needed for subsequent executions.`,
                      `Remove container ${removeTarget.scope}:${removeTarget.owner_id} (${removeTarget.short_id || removeTarget.name})? Host workspace files are preserved.`,
                    )
                : null}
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
    </div>
  );
}
