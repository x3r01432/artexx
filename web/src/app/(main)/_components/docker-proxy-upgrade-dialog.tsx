"use client";

import * as React from "react";

import Link from "next/link";

import { CheckIcon, CopyIcon, ShieldAlertIcon, TerminalIcon } from "lucide-react";
import { toast } from "sonner";

import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { useLiveTranslation } from "@/i18n/use-live-translation";
import { api } from "@/lib/api";

const DISMISS_KEY = "artex.dismiss_docker_proxy_upgrade";

export function resolveUpgradeTag(version?: string | null): string {
  const raw = (version ?? "").trim().replace(/^v(?=\d)/, "");
  return /^\d+\.\d+\.\d+$/.test(raw) ? `v${raw}` : "";
}

export function buildHostUpgradeCommands(tag: string) {
  const isSemver = /^v\d+\.\d+\.\d+$/.test(tag);
  const imageTag = isSemver ? tag : "latest";
  const rawRef = isSemver ? tag : "main";
  const gitCommand = `git pull --ff-only && ./update.sh --upgrade --tag ${imageTag} --skip-git-pull`;
  const syncCommand = [
    "(",
    "  set -e",
    "  mkdir -p scripts",
    "  if [ -f docker-compose.yml ]; then cp docker-compose.yml docker-compose.yml.bak; fi",
    "  for f in docker-compose.yml update.sh scripts/deploy-lib.sh scripts/artex-sandbox-firewall.sh; do",
    `    curl -fsSL "https://raw.githubusercontent.com/RuoJi6/ARTEX/${rawRef}/$f" -o "$f"`,
    "  done",
    "  chmod +x update.sh scripts/deploy-lib.sh scripts/artex-sandbox-firewall.sh",
    `) && ./update.sh --upgrade --tag ${imageTag} --skip-git-pull`,
  ].join("\n");
  return { gitCommand, syncCommand };
}

function readDismissed(): boolean {
  try {
    return typeof window !== "undefined" && window.sessionStorage.getItem(DISMISS_KEY) === "1";
  } catch {
    return false;
  }
}

function writeDismissed(dismissed: boolean) {
  try {
    if (typeof window === "undefined") return;
    if (dismissed) {
      window.sessionStorage.setItem(DISMISS_KEY, "1");
    } else {
      window.sessionStorage.removeItem(DISMISS_KEY);
    }
  } catch {
    // Ignore sessionStorage exceptions in restricted environments.
  }
}

/**
 * Only pops up if you are in Docker sandbox mode and still using the legacy non-authentication docker-socket-proxy (ARTEX_DOCKER_PROXY_TOKEN is not configured).
 * For example, after an old user hot-upgrades the main program through the "one-click update" on the page, he is guided to execute an upgrade command on the host to switch to the authentication agent and install firewall rules;
 * After the host upgrade is completed, ARTEX_DOCKER_PROXY_TOKEN is automatically in place, the backend returns docker_proxy_needs_upgrade=false, and this pop-up window no longer appears.
 */
export function DockerProxyUpgradeDialog() {
  const { isEn } = useLiveTranslation();
  const L = React.useCallback((zh: string, en: string) => (isEn ? en : zh), [isEn]);
  const [open, setOpen] = React.useState(false);
  const [upgradeTag, setUpgradeTag] = React.useState("");
  const [copiedCmd, setCopiedCmd] = React.useState<"" | "git" | "sync">("");

  React.useEffect(() => {
    let alive = true;
    Promise.all([api.sandboxStatus(false), api.version().catch(() => null)])
      .then(([status, ver]) => {
        if (!alive) return;
        const resolved = resolveUpgradeTag(ver?.version);
        if (resolved) {
          setUpgradeTag(resolved);
        }
        if (status?.docker_proxy_needs_upgrade) {
          if (!readDismissed()) {
            setOpen(true);
          }
        } else {
          writeDismissed(false);
        }
      })
      .catch(() => {
        // Silently ignore check failures to avoid disturbing normal use.
      });
    return () => {
      alive = false;
    };
  }, []);

  const handleOpenChange = (next: boolean) => {
    setOpen(next);
    if (!next) {
      writeDismissed(true);
    }
  };

  const handleCopy = async (kind: "git" | "sync", cmd: string) => {
    try {
      await navigator.clipboard.writeText(cmd);
      setCopiedCmd(kind);
      toast.success(L("Upgrade command copied", "Upgrade command copied"));
      window.setTimeout(() => setCopiedCmd((prev) => (prev === kind ? "" : prev)), 2000);
    } catch {
      toast.error(L("Copy failed, please copy the command manually", "Copy failed, please copy manually"));
    }
  };

  if (!open) return null;

  const { gitCommand, syncCommand } = buildHostUpgradeCommands(upgradeTag);

  return (
    <Dialog open={open} onOpenChange={handleOpenChange}>
      <DialogContent className="sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2 text-amber-700 dark:text-amber-400">
            <ShieldAlertIcon className="size-5 shrink-0" />
            {L(
              "Please complete a security upgrade (Docker agent hardening) on the host machine",
              "Host Security Upgrade Required (Docker Proxy Hardening)",
            )}
          </DialogTitle>
          <DialogDescription className="text-left leading-relaxed">
            {L(
              "Detected that an older version of docker-socket-proxy without authentication is still being used. The \"one-click update\" on the page can only replace the artex main control program in the container, and cannot switch the proxy container or write the host firewall rules. Please execute any of the following commands in the host deployment directory to complete the entire upgrade. After completion, this pop-up window will automatically disappear:",
              "Your deployment is still running the legacy unauthenticated docker-socket-proxy. In-app updates only replace the artex control-plane binary and cannot switch the proxy container or apply host firewall rules. Run one of the commands below on your Docker host to finish hardening — this notice will disappear automatically once completed:",
            )}
          </DialogDescription>
        </DialogHeader>

        <div className="space-y-3.5 py-1">
          <div className="space-y-1.5">
            <p className="font-medium text-foreground text-xs">
              {L("Method 1: git clone deployment directory", "Option 1: Git clone deployment")}
            </p>
            <div className="flex items-start justify-between gap-3 rounded-md border bg-muted/40 px-3 py-2.5">
              <div className="flex min-w-0 items-start gap-2">
                <TerminalIcon className="mt-0.5 size-4 shrink-0 text-muted-foreground" />
                <pre className="overflow-x-auto font-mono text-foreground text-xs leading-relaxed">
                  <code>{gitCommand}</code>
                </pre>
              </div>
              <Button
                size="sm"
                variant="outline"
                className="h-7 shrink-0 gap-1.5 px-2.5 text-xs"
                onClick={() => void handleCopy("git", gitCommand)}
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
                "Method 2: Non-git deployment directory (automatically back up old arrangements and synchronize the latest scripts)",
                "Option 2: Non-Git deployment (backs up compose and syncs latest scripts)",
              )}
            </p>
            <div className="flex items-start justify-between gap-3 rounded-md border bg-muted/40 px-3 py-2.5">
              <div className="flex min-w-0 items-start gap-2">
                <TerminalIcon className="mt-0.5 size-4 shrink-0 text-muted-foreground" />
                <pre className="overflow-x-auto font-mono text-foreground text-xs leading-relaxed">
                  <code>{syncCommand}</code>
                </pre>
              </div>
              <Button
                size="sm"
                variant="outline"
                className="h-7 shrink-0 gap-1.5 px-2.5 text-xs"
                onClick={() => void handleCopy("sync", syncCommand)}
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

          <p className="text-muted-foreground text-xs">
            {L(
              "The upgrade will retain the original PostgreSQL data, ./data and ./skills, automatically generate agent keys, enable authenticated least privilege agents and sandbox firewall isolation. You can also view the command again at any time on the \"System → Sandbox Container\" page.",
              "Preserves PostgreSQL data, ./data, and ./skills while auto-generating the proxy token, switching to the hardened authenticating proxy, and applying host sandbox firewall rules. You can also view these commands anytime under System → Sandbox.",
            )}
          </p>
        </div>

        <DialogFooter>
          <Button variant="outline" size="sm" asChild onClick={() => handleOpenChange(false)}>
            <Link href="/system/sandbox">{L("Go to the sandbox management page", "Open Sandbox Page")}</Link>
          </Button>
          <Button size="sm" onClick={() => handleOpenChange(false)}>
            {L("reminder later", "Remind me later")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
