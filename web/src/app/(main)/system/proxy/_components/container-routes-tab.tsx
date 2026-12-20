"use client";

import * as React from "react";

import { PlusIcon, RefreshCwIcon, RouteIcon, SaveIcon, Trash2Icon } from "lucide-react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { localizedError } from "@/i18n/errors";
import { useLiveTranslation } from "@/i18n/use-live-translation";
import { api } from "@/lib/api";
import type { ContainerRouteStatusItem, ProxyPoolEntry, ProxyRoutesState } from "@/lib/types";

export function ContainerRoutesTab({
  proxyPool,
  routesState,
  onRefresh,
}: {
  proxyPool: ProxyPoolEntry[];
  routesState: ProxyRoutesState | null;
  onRefresh: () => Promise<void>;
}) {
  const { isEn, locale, liveT } = useLiveTranslation();
  const L = (zh: string, en: string) => (isEn ? en : zh);
  const formatProxyValue = (raw?: string) => {
    const clean = (raw ?? "").replace(/\s*\((Global|Global)\)\s*$/i, "").trim();
    if (!clean || clean === "direct") return L("direct connection", "Direct");
    return clean;
  };
  const formatEffectiveProxy = (c: ContainerRouteStatusItem) => {
    const base = formatProxyValue(c.effective_proxy);
    if (!c.mode || c.mode === "inherit") {
      return `${base} (${L("overall situation", "Global")})`;
    }
    return base;
  };
  const formatScope = (scope: string) => {
    if (scope === "task") return L("Task", "Task");
    if (scope === "session") return L("dialogue", "Session");
    return scope;
  };
  const formatState = (state?: string) => {
    const normalized = (state ?? "").trim().toLowerCase();
    const labels: Record<string, string> = {
      running: L("Running", "Running"),
      exited: L("Stopped", "Stopped"),
      stopped: L("Stopped", "Stopped"),
      created: L("Created", "Created"),
      paused: L("Suspended", "Paused"),
      inactive: L("Not running", "Inactive"),
    };
    return labels[normalized] ?? (normalized ? (state ?? "") : L("Not running", "Inactive"));
  };

  const [udpPolicy, setUdpPolicy] = React.useState(routesState?.gateway.udp_policy ?? "block_on_proxy");
  const [dnsUpstream, setDnsUpstream] = React.useState(routesState?.gateway.dns_upstream ?? "");
  const [savingGW, setSavingGW] = React.useState(false);
  const [storeErrorTraffic, setStoreErrorTraffic] = React.useState(Boolean(routesState?.gateway.store_error_traffic));
  const [savingErrorToggle, setSavingErrorToggle] = React.useState(false);

  const [newScope, setNewScope] = React.useState<"task" | "session">("task");
  const [newOwnerID, setNewOwnerID] = React.useState("");
  const [newMode, setNewMode] = React.useState<"direct" | "pool" | "proxy">("proxy");
  const [newPoolID, setNewPoolID] = React.useState("__custom__");
  const [newProxyURL, setNewProxyURL] = React.useState("");
  const [newNote, setNewNote] = React.useState("");
  const [savingRoute, setSavingRoute] = React.useState(false);
  const [busyKey, setBusyKey] = React.useState<string | null>(null);

  React.useEffect(() => {
    if (routesState) {
      setUdpPolicy(routesState.gateway.udp_policy || "block_on_proxy");
      setDnsUpstream(routesState.gateway.dns_upstream || "");
      setStoreErrorTraffic(Boolean(routesState.gateway.store_error_traffic));
    }
  }, [routesState]);

  const saveGatewaySettings = async () => {
    setSavingGW(true);
    try {
      await api.updateGatewaySettings({
        udp_policy: udpPolicy,
        dns_upstream: dnsUpstream.trim(),
        store_error_traffic: storeErrorTraffic,
      });
      await onRefresh();
      toast.success(L("The transparent gateway policy has been updated and hot-delivered", "Transparent gateway policy updated"));
    } catch (e) {
      toast.error(e instanceof Error ? e.message : String(e));
    } finally {
      setSavingGW(false);
    }
  };

  const toggleStoreErrorTraffic = async (checked: boolean) => {
    const prev = storeErrorTraffic;
    setStoreErrorTraffic(checked);
    setSavingErrorToggle(true);
    try {
      await api.updateGatewaySettings({ store_error_traffic: checked });
      await onRefresh();
      toast.success(
        checked
          ? L("Error traffic storage has been enabled (connection failure/DNS errors will be logged)", "Error traffic storage enabled")
          : L("Error traffic storage has been turned off (only normal, transparent and intercepted traffic is stored)", "Error traffic storage disabled (default)"),
      );
    } catch (e) {
      setStoreErrorTraffic(prev);
      toast.error(e instanceof Error ? e.message : String(e));
    } finally {
      setSavingErrorToggle(false);
    }
  };

  const handleAddRoute = async (e: React.FormEvent) => {
    e.preventDefault();
    const owner = newOwnerID.trim();
    if (!owner) {
      toast.error(L("Please fill in task ID or session ID", "Enter a task ID or session ID"));
      return;
    }
    setSavingRoute(true);
    try {
      await api.putProxyRoute(newScope, owner, {
        mode: newMode,
        proxy_pool_id: newMode === "proxy" && newPoolID !== "__custom__" ? newPoolID : undefined,
        proxy_url: newMode === "proxy" && newPoolID === "__custom__" ? newProxyURL.trim() : undefined,
        note: newNote.trim(),
      });
      setNewOwnerID("");
      setNewProxyURL("");
      setNewNote("");
      await onRefresh();
      toast.success(L("Container export routing has taken effect", "Container egress route saved"));
    } catch (err) {
      toast.error(localizedError(err, liveT));
    } finally {
      setSavingRoute(false);
    }
  };

  const quickUpdateRow = async (item: ContainerRouteStatusItem, selection: string) => {
    const key = `${item.scope}:${item.owner_id}`;
    setBusyKey(key);
    try {
      if (selection === "__inherit__") {
        await api.deleteProxyRoute(item.scope, item.owner_id);
      } else if (selection === "__direct__") {
        await api.putProxyRoute(item.scope, item.owner_id, { mode: "direct", note: item.note });
      } else if (selection === "__pool__") {
        await api.putProxyRoute(item.scope, item.owner_id, { mode: "pool", note: item.note });
      } else if (selection.startsWith("pool:")) {
        await api.putProxyRoute(item.scope, item.owner_id, {
          mode: "proxy",
          proxy_pool_id: selection.slice(5),
          note: item.note,
        });
      }
      await onRefresh();
      toast.success(L("Container egress route updated", "Container egress route updated"));
    } catch (e) {
      toast.error(localizedError(e, liveT));
    } finally {
      setBusyKey(null);
    }
  };

  const deleteRowRoute = async (item: ContainerRouteStatusItem) => {
    const key = `${item.scope}:${item.owner_id}`;
    setBusyKey(key);
    try {
      await api.deleteProxyRoute(item.scope, item.owner_id);
      await onRefresh();
      toast.success(L("Inherited global proxy restored", "Reverted to global proxy"));
    } catch (e) {
      toast.error(localizedError(e, liveT));
    } finally {
      setBusyKey(null);
    }
  };

  const gw = routesState?.gateway;
  const containers = routesState?.containers ?? [];

  return (
    <div className="min-w-0 space-y-4">
      {/* Transparent Gateway Status & Policy Card */}
      <Card>
        <CardHeader className="flex flex-row flex-wrap items-start justify-between gap-3">
          <div>
            <CardTitle className="flex items-center gap-2 text-base">
              <RouteIcon className="size-4" />
              {L("Full traffic transparent gateway status and policy", "Transparent Gateway Status & Policy")}
              <Badge
                variant={gw?.connected ? "default" : "secondary"}
                className={gw?.connected ? "bg-emerald-600 text-white hover:bg-emerald-600" : "text-muted-foreground"}
              >
                {(() => {
                  if (!gw?.connected) return L("Gateway not connected", "Gateway Offline");
                  return gw.embedded ? L("Built-in running", "Embedded Online") : L("Gateway online", "Gateway Online");
                })()}
              </Badge>
            </CardTitle>
            <CardDescription className="mt-1">
              {L(
                "artex-gateway transparently takes over all TCP/DNS/UDP outbound traffic of the sandbox container through the bridge, eliminating environment variable bypass, and uniformly applies egress blacklists and upstream proxies.",
                "artex-gateway transparently intercepts all sandbox TCP, DNS, and UDP egress at the bridge layer to prevent proxy-env bypass.",
              )}
            </CardDescription>
          </div>
          <Button size="sm" variant="outline" onClick={() => void onRefresh()}>
            <RefreshCwIcon className="mr-1.5 size-3.5" />
            {L("Refresh", "Refresh")}
          </Button>
        </CardHeader>
        <CardContent className="space-y-4">
          <div className="grid gap-4 md:grid-cols-2">
            <div className="space-y-1.5">
              <Label className="text-xs">{L("Non-DNS UDP egress policy", "Non-DNS UDP Policy")}</Label>
              <Select value={udpPolicy} onValueChange={setUdpPolicy}>
                <SelectTrigger className="h-9 text-xs">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="block_on_proxy">
                    {L(
                      "Block UDP when enabling the proxy (OPSEC recommendation to prevent real IP leakage)",
                      "Block UDP when proxy active (OPSEC default)",
                    )}
                  </SelectItem>
                  <SelectItem value="block">{L("Always block non-DNS UDP", "Always block non-DNS UDP")}</SelectItem>
                  <SelectItem value="direct">
                    {L("Allow UDP direct connections (still subject to blacklist/SSRF restrictions)", "Allow direct UDP (still filtered)")}
                  </SelectItem>
                </SelectContent>
              </Select>
            </div>
            <div className="space-y-1.5">
              <Label className="text-xs">
                {L("Upstream DNS server (leave blank to use host/8.8.8.8:53)", "Upstream DNS (empty = system / 8.8.8.8:53)")}
              </Label>
              <div className="flex gap-2">
                <Input
                  value={dnsUpstream}
                  onChange={(e) => setDnsUpstream(e.target.value)}
                  placeholder="8.8.8.8:53 / 1.1.1.1:53"
                  className="h-9 font-mono text-xs"
                />
                <Button
                  size="sm"
                  className="h-9 shrink-0"
                  disabled={savingGW}
                  onClick={() => void saveGatewaySettings()}
                >
                  <SaveIcon className="mr-1.5 size-3.5" />
                  {L("Save strategy", "Save")}
                </Button>
              </div>
            </div>
          </div>
          <div className="flex items-center justify-between gap-4 rounded-md border bg-muted/20 px-3 py-2.5">
            <div className="min-w-0">
              <Label htmlFor="gateway-store-error-traffic" className="font-medium text-xs">
                {L(
                  "Storage error traffic (TCP/UDP connection failure, DNS resolution error)",
                  "Store Error Traffic (failed TCP/UDP & DNS errors)",
                )}
              </Label>
              <p className="mt-0.5 text-muted-foreground text-xs">
                {L(
                  "Off by default: Release, transparent transmission, and blacklist interception traffic are stored by default, and error records such as port scanning/timeout are not stored in the database. After enabling it, you can troubleshoot failed connections on the \"Traffic\" page.",
                  "Off by default: allowed, passthrough, and blocked flows are stored, while connection/DNS errors are dropped. Enable to inspect failed connections on the Traffic page.",
                )}
              </p>
            </div>
            <Switch
              id="gateway-store-error-traffic"
              checked={storeErrorTraffic}
              disabled={savingErrorToggle || savingGW}
              onCheckedChange={(checked) => void toggleStoreErrorTraffic(checked)}
            />
          </div>
          {gw?.last_seen ? (
            <p className="font-mono text-muted-foreground text-xs">
              {L("Gateway ID:", "Gateway ID: ")}
              {gw.gateway_id || "artex-gateway"} · {L("Recent heartbeat:", "Last heartbeat: ")}
              {new Date(gw.last_seen).toLocaleString(locale)}
            </p>
          ) : null}
        </CardContent>
      </Card>

      {/* Add Per-Container / Task Proxy Route Override */}
      <Card>
        <CardHeader>
          <CardTitle className="text-base">
            {L("Override exit agents by task/container", "Per-Task / Container Egress Override")}
          </CardTitle>
          <CardDescription>
            {L("The global egress agent is inherited by default (currently:", "Containers inherit the global egress proxy by default (current: ")}
            <span className="font-mono">{formatProxyValue(routesState?.global_proxy)}</span>
            {L(
              "). Proxy pool nodes, custom proxies, or forced direct connections can be individually specified for specific tasks or session containers, and HTTP/TCP/DNS will take effect in real time.",
              "). Override any task or session container with a pool node, custom proxy, or direct egress.",
            )}
          </CardDescription>
        </CardHeader>
        <CardContent className="space-y-4">
          <form onSubmit={handleAddRoute} className="grid gap-2 md:grid-cols-12">
            <div className="md:col-span-2">
              <Select value={newScope} onValueChange={(v) => setNewScope(v as "task" | "session")}>
                <SelectTrigger className="h-8 text-xs">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="task">{L("task", "Task")}</SelectItem>
                  <SelectItem value="session">{L("conversation", "Session")}</SelectItem>
                </SelectContent>
              </Select>
            </div>
            <div className="md:col-span-2">
              <Input
                value={newOwnerID}
                onChange={(e) => setNewOwnerID(e.target.value)}
                placeholder={newScope === "task" ? L("Task ID, such as 42", "Task ID, e.g. 42") : L("Session ID", "Session ID")}
                className="h-8 font-mono text-xs"
              />
            </div>
            <div className="md:col-span-2">
              <Select value={newMode} onValueChange={(v) => setNewMode(v as "direct" | "pool" | "proxy")}>
                <SelectTrigger className="h-8 text-xs">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="proxy">{L("designated agent", "Use proxy")}</SelectItem>
                  <SelectItem value="pool">{L("Agent pool (automatic rotation)", "Proxy pool (auto-rotate)")}</SelectItem>
                  <SelectItem value="direct">{L("Forced direct connection", "Force direct")}</SelectItem>
                </SelectContent>
              </Select>
            </div>
            {newMode === "proxy" ? (
              <div className="md:col-span-3">
                <Select value={newPoolID} onValueChange={setNewPoolID}>
                  <SelectTrigger className="h-8 text-xs">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="__custom__">{L("Manually enter the proxy URL", "Custom proxy URL")}</SelectItem>
                    {proxyPool.map((p) => (
                      <SelectItem key={p.id} value={p.id}>
                        {p.name || p.url}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
            ) : null}
            {newMode === "proxy" && newPoolID === "__custom__" ? (
              <div className="md:col-span-3">
                <Input
                  value={newProxyURL}
                  onChange={(e) => setNewProxyURL(e.target.value)}
                  placeholder="socks5://127.0.0.1:1080"
                  className="h-8 font-mono text-xs"
                />
              </div>
            ) : (
              <div className={newMode === "proxy" ? "md:col-span-3" : "md:col-span-6"}>
                <Input
                  value={newNote}
                  onChange={(e) => setNewNote(e.target.value)}
                  placeholder={L("Remarks (optional)", "Note (optional)")}
                  className="h-8 text-xs"
                />
              </div>
            )}
            <div className="flex justify-end md:col-span-12">
              <Button type="submit" size="sm" className="h-8" disabled={savingRoute}>
                <PlusIcon className="mr-1.5 size-3.5" />
                {L("Apply override rules", "Save Override")}
              </Button>
            </div>
          </form>

          {/* Active Containers & Persisted Route Rules Table */}
          <div className="w-full min-w-0 overflow-x-auto rounded-lg border">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{L("Belong", "Owner")}</TableHead>
                  <TableHead>{L("Container/IP", "Container / IP")}</TableHead>
                  <TableHead>{L("Status", "State")}</TableHead>
                  <TableHead>{L("Currently effective export", "Effective Egress")}</TableHead>
                  <TableHead className="w-[220px]">{L("Quick switch", "Quick Override")}</TableHead>
                  <TableHead className="w-[70px] text-right">{L("Operation", "Action")}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {containers.length === 0 ? (
                  <TableRow>
                    <TableCell colSpan={6} className="py-10 text-center text-muted-foreground text-sm">
                      {L(
                        "There are no running sandbox containers or custom routing rules yet",
                        "No active sandbox containers or custom egress route overrides",
                      )}
                    </TableCell>
                  </TableRow>
                ) : (
                  containers.map((c) => {
                    const key = `${c.scope}:${c.owner_id}`;
                    let currentVal = "__custom__";
                    if (c.mode === "inherit") {
                      currentVal = "__inherit__";
                    } else if (c.mode === "direct") {
                      currentVal = "__direct__";
                    } else if (c.mode === "pool") {
                      currentVal = "__pool__";
                    } else if (c.proxy_pool_id) {
                      currentVal = `pool:${c.proxy_pool_id}`;
                    }
                    return (
                      <TableRow key={key}>
                        <TableCell className="font-mono text-xs">
                          <Badge variant={c.scope === "task" ? "secondary" : "outline"} className="mr-1.5">
                            {formatScope(c.scope)}
                          </Badge>
                          {c.owner_id}
                        </TableCell>
                        <TableCell className="font-mono text-muted-foreground text-xs">
                          <div>{c.container_name || "—"}</div>
                          {c.ip ? <div className="text-[11px]">{c.ip}</div> : null}
                        </TableCell>
                        <TableCell>
                          <Badge variant="outline" className="font-mono text-[11px]">
                            {formatState(c.state)}
                          </Badge>
                        </TableCell>
                        <TableCell className="max-w-[260px] truncate font-mono text-xs" title={formatEffectiveProxy(c)}>
                          {formatEffectiveProxy(c)}
                        </TableCell>
                        <TableCell>
                          <Select
                            value={currentVal}
                            disabled={busyKey === key}
                            onValueChange={(val) => {
                              if (val !== "__custom__") {
                                void quickUpdateRow(c, val);
                              }
                            }}
                          >
                            <SelectTrigger className="h-8 text-xs">
                              <SelectValue />
                            </SelectTrigger>
                            <SelectContent>
                              <SelectItem value="__inherit__">{L("Inherit global agent", "Inherit global")}</SelectItem>
                              <SelectItem value="__direct__">{L("Forced direct connection", "Force direct")}</SelectItem>
                              <SelectItem value="__pool__">{L("Agent pool (automatic rotation)", "Proxy pool (auto-rotate)")}</SelectItem>
                              {currentVal === "__custom__" ? (
                                <SelectItem value="__custom__">{L("Custom proxy URL", "Custom proxy URL")}</SelectItem>
                              ) : null}
                              {proxyPool.map((p) => (
                                <SelectItem key={p.id} value={`pool:${p.id}`}>
                                  {L("Node:", "Node: ")}
                                  {p.name || p.url}
                                </SelectItem>
                              ))}
                            </SelectContent>
                          </Select>
                        </TableCell>
                        <TableCell className="text-right">
                          {c.mode !== "inherit" ? (
                            <Button
                              size="icon"
                              variant="ghost"
                              className="size-7 text-muted-foreground hover:text-destructive"
                              disabled={busyKey === key}
                              title={L("Restore inheritance global", "Revert to global")}
                              onClick={() => void deleteRowRoute(c)}
                            >
                              <Trash2Icon className="size-3.5" />
                            </Button>
                          ) : null}
                        </TableCell>
                      </TableRow>
                    );
                  })
                )}
              </TableBody>
            </Table>
          </div>
        </CardContent>
      </Card>
    </div>
  );
}
