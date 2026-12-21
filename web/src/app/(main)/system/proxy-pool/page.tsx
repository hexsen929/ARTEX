"use client";

import * as React from "react";

import Link from "next/link";

import { toast } from "sonner";

import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { t } from "@/i18n";
import { http } from "@/lib/api";

type PoolNode = {
  id: string;
  name: string;
  type: string;
  server: string;
  port: number;
  country?: string;
  sticky_minutes: number;
  credentials_set: boolean;
  disabled: boolean;
};
type NodeCredentials = { username: string; password: string; cipher: string; uuid: string };
type PoolSettings = {
  auto: boolean;
  mihomo_path: string;
  health_url: string;
  health_interval_seconds: number;
  health_timeout_ms: number;
  rotate_seconds: number;
  exhaustion: string;
};
type PoolResponse = {
  config: PoolSettings & {
    enabled: boolean;
    pinned_id?: string;
    nodes: PoolNode[];
    subscriptions: { id: string; name: string; url_set: boolean }[];
  };
  added?: number;
  rejected?: number;
  status: {
    requested_enabled: boolean;
    enabled: boolean;
    auto: boolean;
    backend?: string;
    state: string;
    error?: string;
    current_id?: string;
    pinned_id?: string;
    checked_at?: string;
    health: {
      id: string;
      checked_at?: string;
      healthy: boolean;
      checking?: boolean;
      delay_ms: number;
      failures: number;
    }[];
  };
};

const credentialFieldLabels: Record<keyof NodeCredentials, string> = {
  username: "Username",
  password: "Password",
  cipher: "Cipher",
  uuid: "UUID",
};

function nodeHealthLabel(health?: PoolResponse["status"]["health"][number]) {
  if (health?.checking) return t("Testing...");
  if (!health?.checked_at) return t("Not checked");
  return health.healthy ? `${health.delay_ms} ms · ${t("Reachable")}` : t("Unreachable");
}

const initialSettings: PoolSettings = {
  auto: false,
  mihomo_path: "",
  health_url: "https://www.gstatic.com/generate_204",
  health_interval_seconds: 60,
  health_timeout_ms: 5000,
  rotate_seconds: 0,
  exhaustion: "fail_closed",
};
const poolStateLabels: Record<string, string> = {
  disabled: "Pool is off",
  ready: "Ready",
  exhausted: "No healthy proxy nodes",
  unavailable: "Proxy process unavailable",
};

export default function ProxyPoolPage() {
  const [pool, setPool] = React.useState<PoolResponse | null>(null);
  const [settings, setSettings] = React.useState<PoolSettings>(initialSettings);
  const [busy, setBusy] = React.useState(false);
  const [error, setError] = React.useState("");
  const [content, setContent] = React.useState("");
  const [importReport, setImportReport] = React.useState("");
  const [subscriptionName, setSubscriptionName] = React.useState("");
  const [subscriptionURL, setSubscriptionURL] = React.useState("");
  const [gatewayURI, setGatewayURI] = React.useState("");
  const [gatewayCountry, setGatewayCountry] = React.useState("");
  const [gatewaySticky, setGatewaySticky] = React.useState(10);
  const [selectedNodeIDs, setSelectedNodeIDs] = React.useState<Set<string>>(new Set());
  const [nodeCredentials, setNodeCredentials] = React.useState<Record<string, NodeCredentials>>({});
  const [visibleCredentials, setVisibleCredentials] = React.useState<Set<string>>(new Set());
  const [editingCredentials, setEditingCredentials] = React.useState<Set<string>>(new Set());
  const [credentialBusy, setCredentialBusy] = React.useState<Set<string>>(new Set());
  const [nodeQuery, setNodeQuery] = React.useState("");
  const [nodePage, setNodePage] = React.useState(0);

  const refresh = React.useCallback(async (resetForm = false) => {
    const next = await http<PoolResponse>("/proxy-pool");
    setPool(next);
    setError("");
    if (resetForm) {
      const c = next.config;
      setSettings({
        auto: c.auto,
        mihomo_path: c.mihomo_path,
        health_url: c.health_url,
        health_interval_seconds: c.health_interval_seconds,
        health_timeout_ms: c.health_timeout_ms,
        rotate_seconds: c.rotate_seconds,
        exhaustion: c.exhaustion,
      });
    }
  }, []);

  React.useEffect(() => {
    void refresh(true).catch((e: Error) => setError(e.message));
  }, [refresh]);
  const probing = !!pool?.status.health.some((health) => health.checking);
  React.useEffect(() => {
    if (busy) return;
    const timer = window.setInterval(
      () => {
        if (document.visibilityState === "visible") void refresh().catch((e: Error) => setError(e.message));
      },
      probing ? 2000 : 10000,
    );
    return () => window.clearInterval(timer);
  }, [refresh, busy, probing]);

  React.useEffect(() => {
    if (!pool) return;
    const existing = new Set(pool.config.nodes.map((node) => node.id));
    setSelectedNodeIDs((current) => {
      const next = new Set([...current].filter((id) => existing.has(id)));
      return next.size === current.size ? current : next;
    });
    setVisibleCredentials((current) => {
      const next = new Set([...current].filter((id) => existing.has(id)));
      return next.size === current.size ? current : next;
    });
    setEditingCredentials((current) => {
      const next = new Set([...current].filter((id) => existing.has(id)));
      return next.size === current.size ? current : next;
    });
    setNodeCredentials((current) => {
      const next = Object.fromEntries(Object.entries(current).filter(([id]) => existing.has(id)));
      return Object.keys(next).length === Object.keys(current).length ? current : next;
    });
  }, [pool]);

  const mutate = async (path: string, body?: unknown, method = "POST", resetForm = false) => {
    setBusy(true);
    try {
      const result = await http<PoolResponse>(`/proxy-pool${path}`, {
        method,
        ...(body === undefined ? {} : { body: JSON.stringify(body) }),
      });
      setPool(result);
      setError("");
      if (path === "/import")
        setImportReport(
          t("Import complete: {added} new nodes, {rejected} rejected.", {
            added: result.added ?? 0,
            rejected: result.rejected ?? 0,
          }),
        );
      if (path === "/control") setSettings((current) => ({ ...current, auto: result.config.auto }));
      if (resetForm) await refresh(true);
      toast.success(t("Proxy pool updated"));
      return true;
    } catch (e) {
      toast.error((e as Error).message);
      await refresh().catch(() => undefined);
      return false;
    } finally {
      setBusy(false);
    }
  };
  const control = (action: string, node_id?: string) => void mutate("/control", { action, node_id });
  const testNodes = async (ids: string[]) => {
    try {
      const next = await http<PoolResponse>("/proxy-pool/check", {
        method: "POST",
        body: JSON.stringify({ node_ids: ids }),
      });
      setPool(next);
      setError("");
    } catch (e) {
      toast.error((e as Error).message);
      await refresh().catch(() => undefined);
    }
  };
  const setNodeCredential = (id: string, key: keyof NodeCredentials, value: string) => {
    setNodeCredentials((current) => ({
      ...current,
      [id]: { ...(current[id] ?? { username: "", password: "", cipher: "", uuid: "" }), [key]: value },
    }));
  };
  const showNodeCredentials = async (id: string, edit = false) => {
    setCredentialBusy((current) => new Set(current).add(id));
    try {
      const values = await http<NodeCredentials>(`/proxy-pool/nodes/${encodeURIComponent(id)}/credentials`);
      setNodeCredentials((current) => ({ ...current, [id]: values }));
      setVisibleCredentials((current) => new Set(current).add(id));
      if (edit) setEditingCredentials((current) => new Set(current).add(id));
    } catch (e) {
      toast.error((e as Error).message);
    } finally {
      setCredentialBusy((current) => {
        const next = new Set(current);
        next.delete(id);
        return next;
      });
    }
  };
  const hideNodeCredentials = (id: string) => {
    setVisibleCredentials((current) => {
      const next = new Set(current);
      next.delete(id);
      return next;
    });
    setEditingCredentials((current) => {
      const next = new Set(current);
      next.delete(id);
      return next;
    });
    setNodeCredentials((current) => {
      const next = { ...current };
      delete next[id];
      return next;
    });
  };
  const cancelNodeCredentialEdit = (id: string) => {
    setEditingCredentials((current) => {
      const next = new Set(current);
      next.delete(id);
      return next;
    });
    void showNodeCredentials(id);
  };
  const saveNodeCredentials = async (id: string) => {
    const values = nodeCredentials[id];
    if (!values) return;
    const ok = await mutate(`/nodes/${encodeURIComponent(id)}`, values, "PUT");
    if (ok)
      setEditingCredentials((current) => {
        const next = new Set(current);
        next.delete(id);
        return next;
      });
  };
  const deleteSelectedNodes = () => {
    if (!selectedNodeIDs.size) return;
    const ids = [...selectedNodeIDs];
    const remainingActive = pool?.config.nodes.some((node) => !node.disabled && !selectedNodeIDs.has(node.id));
    const warning =
      pool?.config.enabled && !remainingActive
        ? `\n${t("The proxy pool will turn off because no enabled nodes remain.")}`
        : "";
    if (window.confirm(`${t("Delete {count} selected proxy nodes?", { count: ids.length })}${warning}`)) {
      void mutate("/nodes", { ids }, "DELETE").then((ok) => {
        if (ok) setSelectedNodeIDs(new Set());
      });
    }
  };
  const running = !!pool?.status.enabled;
  const totalNodes = pool?.config.nodes.length ?? 0;
  const activeNodes = pool?.config.nodes.filter((node) => !node.disabled).length ?? 0;
  const filteredNodes = React.useMemo(() => {
    const query = nodeQuery.trim().toLocaleLowerCase();
    const nodes = pool?.config.nodes ?? [];
    if (!query) return nodes;
    return nodes.filter((node) => `${node.name} ${node.type} ${node.server} ${node.port} ${node.id}`.toLocaleLowerCase().includes(query));
  }, [nodeQuery, pool?.config.nodes]);
  const nodePageSize = 50;
  const nodePageCount = Math.max(1, Math.ceil(filteredNodes.length / nodePageSize));
  const currentNodePage = Math.min(nodePage, nodePageCount - 1);
  const visibleNodes = filteredNodes.slice(currentNodePage * nodePageSize, (currentNodePage + 1) * nodePageSize);
  const healthyNodes =
    pool?.status.health.filter(
      (health) => health.healthy && pool.config.nodes.some((node) => node.id === health.id && !node.disabled),
    ).length ?? 0;
  const loadFile = async (event: React.ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0];
    event.target.value = "";
    if (!file) return;
    if (file.size > 4 * 1024 * 1024) {
      toast.error(t("Proxy files must be 4 MB or smaller."));
      return;
    }
    setBusy(true);
    try {
      setContent(await file.text());
      setImportReport(t("File loaded. Review the list and click Import nodes."));
    } catch {
      toast.error(t("Could not read the proxy file."));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="mx-auto flex w-full max-w-6xl flex-col gap-4" data-testid="proxy-pool-page">
      <div>
        <h1 className="text-2xl font-semibold">{t("HTTP / SOCKS proxy pool")}</h1>
        <p className="text-muted-foreground mt-1 text-sm">
          {t("Import HTTP or SOCKS proxies, then turn on the pool when you want OpenAI to use them.")}
        </p>
        <Link href="/system/settings#global-proxy" className="mt-2 inline-block text-sm text-primary hover:underline">
          {t("Open single global proxy settings")}
        </Link>
      </div>
      {error && (
        <div role="alert" className="border-destructive/50 text-destructive rounded-md border p-3 text-sm">
          {error}
        </div>
      )}

      <Card>
        <CardHeader>
          <CardTitle>{t("Proxy pool status")}</CardTitle>
          <CardDescription data-testid="proxy-pool-state">
            {pool ? t(poolStateLabels[pool.status.state] ?? "Proxy process unavailable") : t("Loading...")}
          </CardDescription>
        </CardHeader>
        <CardContent className="space-y-3">
          <div className="flex items-center justify-between gap-4 rounded-md border p-3">
            <div className="space-y-1">
              <Label htmlFor="pool-enabled">{t("Enable managed proxy pool")}</Label>
              <p className="text-muted-foreground text-xs">{t("Changes take effect immediately.")}</p>
            </div>
            <Switch
              id="pool-enabled"
              data-testid="proxy-pool-enable"
              checked={pool?.config.enabled ?? false}
              onCheckedChange={(enabled) => void mutate("/config", { enabled }, "PUT")}
              disabled={busy || !pool || (!pool.config.enabled && activeNodes === 0)}
            />
          </div>
          {pool && !pool.config.enabled && (
            <p className="text-muted-foreground text-sm" data-testid="proxy-pool-start-help">
              {totalNodes === 0
                ? t("No nodes yet. Import HTTP or SOCKS proxies below to get started.")
                : activeNodes === 0
                  ? t("All nodes are disabled. Enable a node below before turning on the pool.")
                  : t("The pool is off. Turn on the switch above to use these nodes.")}
            </p>
          )}
          {pool?.status.error && (
            <p role="alert" className="text-destructive text-sm">
              {pool.status.error}
            </p>
          )}
          <p className="text-muted-foreground text-sm" data-testid="proxy-pool-counts">
            {t("{total} nodes · {active} enabled · {disabled} disabled", {
              total: totalNodes,
              active: activeNodes,
              disabled: totalNodes - activeNodes,
            })}
          </p>
          <p className="text-muted-foreground text-sm">
            {t("Healthy nodes")}:{" "}
            {pool?.status.health.some(
              (health) =>
                health.checked_at &&
                !health.checked_at.startsWith("0001-") &&
                pool.config.nodes.some((node) => node.id === health.id && !node.disabled),
            )
              ? `${healthyNodes} / ${activeNodes}`
              : t("Not checked")}{" "}
            · {t("Current node")}: {pool?.config.nodes.find((node) => node.id === pool.status.current_id)?.name ?? "—"}
          </p>
          {running && (
            <div className="flex flex-wrap gap-2">
              <Button
                variant="outline"
                disabled={busy || !running || !!pool?.status.pinned_id}
                onClick={() => control("rotate")}
                data-testid="proxy-pool-rotate"
              >
                {t("Rotate proxy")}
              </Button>
              <Button
                variant="outline"
                disabled={busy || !running}
                onClick={() => control(pool?.status.auto ? "auto_off" : "auto_on")}
              >
                {pool?.status.auto ? t("Pause automatic switching") : t("Enable automatic switching")}
              </Button>
            </div>
          )}
          <p className="text-muted-foreground text-xs">
            {pool?.config.enabled
              ? t("If all enabled nodes fail, requests stay on the pool and may be blocked.")
              : t("While the pool is off, OpenAI uses your global proxy settings.")}
          </p>
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>{t("Import HTTP / SOCKS proxies")}</CardTitle>
          <CardDescription>
            {t(
              "Paste one proxy URL per line, or choose a TXT, YAML or JSON file. Importing adds nodes without turning on the pool.",
            )}
          </CardDescription>
        </CardHeader>
        <CardContent className="space-y-3">
          <Label htmlFor="pool-node-content">{t("HTTP / SOCKS proxy list")}</Label>
          <Textarea
            id="pool-node-content"
            data-testid="proxy-pool-import-content"
            value={content}
            onChange={(e) => {
              setContent(e.target.value);
              setImportReport("");
            }}
            placeholder={"http://127.0.0.1:8080\nsocks5://user:password@127.0.0.1:1080"}
            rows={4}
            disabled={busy}
            autoComplete="off"
            spellCheck={false}
          />
          <div className="space-y-2">
            <Label htmlFor="pool-import-file">{t("Choose proxy file")}</Label>
            <Input
              id="pool-import-file"
              type="file"
              accept=".txt,.yaml,.yml,.json"
              disabled={busy || !pool}
              onChange={(event) => void loadFile(event)}
              data-testid="proxy-pool-import-file"
            />
          </div>
          <p className="text-muted-foreground text-xs">
            {t(
              "Supported: http://, https://, socks5:// and socks5h://. Add user:password@ before the host when needed.",
            )}
          </p>
          {importReport && (
            <p role="status" className="text-sm" data-testid="proxy-pool-import-report">
              {importReport}
            </p>
          )}
          <Button
            disabled={busy || !pool || !content.trim()}
            data-testid="proxy-pool-import"
            onClick={() =>
              void mutate("/import", { content }).then((ok) => {
                if (ok) setContent("");
              })
            }
          >
            {t("Import nodes")}
          </Button>
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div>
              <CardTitle>{t("Proxy nodes")}</CardTitle>
              <CardDescription>{t("Pinning fixes the selected node; unpin before rotating.")}</CardDescription>
            </div>
            <div className="flex flex-wrap gap-2">
              <Button
                variant="outline"
                size="sm"
                disabled={busy || !pool?.config.nodes.length || probing}
                onClick={() => void testNodes(pool?.config.nodes.map((node) => node.id) ?? [])}
                data-testid="proxy-pool-check-all"
              >
                {t("Test all nodes")}
              </Button>
              <Button
                variant="destructive"
                size="sm"
                disabled={busy || !selectedNodeIDs.size}
                onClick={deleteSelectedNodes}
                data-testid="proxy-pool-delete-selected"
              >
                {t("Delete selected ({count})", { count: selectedNodeIDs.size })}
              </Button>
            </div>
          </div>
        </CardHeader>
        <CardContent className="space-y-3">
          <div className="flex flex-wrap items-center gap-3">
            <Input
              aria-label={t("Search proxy nodes")}
              placeholder={t("Search proxy nodes")}
              value={nodeQuery}
              onChange={(event) => { setNodeQuery(event.target.value); setNodePage(0); }}
              className="min-w-56 max-w-md"
            />
            <span className="text-muted-foreground text-xs">
              {t("Showing {start}–{end} of {total}", {
                start: filteredNodes.length ? currentNodePage * nodePageSize + 1 : 0,
                end: Math.min(filteredNodes.length, (currentNodePage + 1) * nodePageSize),
                total: filteredNodes.length,
              })}
            </span>
          </div>
          {!!pool?.config.nodes.length && (
            <label className="flex items-center gap-2 text-sm">
              <input
                type="checkbox"
                aria-label={t("Select all proxy nodes")}
                checked={filteredNodes.length > 0 && filteredNodes.every((node) => selectedNodeIDs.has(node.id))}
                onChange={(event) =>
                  setSelectedNodeIDs((current) => {
                    const next = new Set(current);
                    for (const node of filteredNodes) {
                      if (event.target.checked) next.add(node.id);
                      else next.delete(node.id);
                    }
                    return next;
                  })
                }
              />
              {t("Select all")}
            </label>
          )}
          {pool?.config.nodes.length === 0 && (
            <p className="text-muted-foreground text-sm">{t("No proxy nodes imported")}</p>
          )}
          {!!pool?.config.nodes.length && filteredNodes.length === 0 && (
            <p className="text-muted-foreground text-sm">{t("No proxy nodes match the search")}</p>
          )}
          {visibleNodes.map((node) => {
            if (!pool) return null;
            const health = pool.status.health.find((h) => h.id === node.id);
            const pinned = pool.status.pinned_id === node.id;
            const credential = nodeCredentials[node.id];
            const editing = editingCredentials.has(node.id);
            return (
              <div
                key={node.id}
                className="flex flex-wrap items-center justify-between gap-3 rounded-md border p-3"
                data-testid="proxy-pool-node"
              >
                <div className="flex min-w-0 flex-1 items-start gap-3">
                  <input
                    type="checkbox"
                    aria-label={t("Select proxy node {name}", { name: node.name })}
                    checked={selectedNodeIDs.has(node.id)}
                    onChange={(event) =>
                      setSelectedNodeIDs((current) => {
                        const next = new Set(current);
                        if (event.target.checked) next.add(node.id);
                        else next.delete(node.id);
                        return next;
                      })
                    }
                  />
                  <div className="min-w-0 flex-1 space-y-1">
                    <p className="font-medium break-all">
                      {node.name}{" "}
                      <span className="text-muted-foreground text-xs">
                        {node.disabled ? t("Disabled") : t("Enabled")}
                      </span>{" "}
                      {pool.status.current_id === node.id && (
                        <span className="text-primary text-xs">{t("Current node")}</span>
                      )}
                    </p>
                    <p className="text-muted-foreground text-xs break-all">
                      {node.type} · {node.server}:{node.port} {node.country ? `· ${node.country.toUpperCase()}` : ""} ·{" "}
                      {nodeHealthLabel(health)}
                      {pinned ? ` · ${t("Pinned")}` : ""}
                    </p>
                  </div>
                </div>
                <div className="flex flex-wrap gap-2">
                  <Button
                    variant="outline"
                    size="sm"
                    disabled={busy || !!health?.checking}
                    onClick={() => void testNodes([node.id])}
                    data-testid="proxy-pool-node-check"
                  >
                    {health?.checking ? t("Testing...") : t("Test node")}
                  </Button>
                  <Button
                    variant="outline"
                    size="sm"
                    disabled={busy || credentialBusy.has(node.id)}
                    onClick={() =>
                      visibleCredentials.has(node.id) ? hideNodeCredentials(node.id) : void showNodeCredentials(node.id)
                    }
                  >
                    {visibleCredentials.has(node.id) ? t("Hide credentials") : t("View credentials")}
                  </Button>
                  <Button
                    variant="outline"
                    size="sm"
                    disabled={busy || credentialBusy.has(node.id)}
                    onClick={() => void showNodeCredentials(node.id, true)}
                  >
                    {t("Edit credentials")}
                  </Button>
                  <Button
                    variant="outline"
                    size="sm"
                    disabled={busy}
                    data-testid="proxy-pool-node-toggle"
                    onClick={() =>
                      void mutate(`/nodes/${encodeURIComponent(node.id)}`, { disabled: !node.disabled }, "PUT")
                    }
                  >
                    {node.disabled ? t("Enable proxy node") : t("Disable proxy node")}
                  </Button>
                  <Button
                    variant="outline"
                    size="sm"
                    disabled={busy || !running || (node.disabled && !pinned)}
                    onClick={() => control(pinned ? "unpin" : "pin", node.id)}
                  >
                    {pinned ? t("Unpin proxy node") : t("Pin proxy node")}
                  </Button>
                  <Button
                    variant="ghost"
                    size="sm"
                    disabled={busy}
                    onClick={() => {
                      const remainingActive = pool.config.nodes.some(
                        (candidate) => candidate.id !== node.id && !candidate.disabled,
                      );
                      const warning =
                        pool.config.enabled && !remainingActive
                          ? `\n${t("The proxy pool will turn off because no enabled nodes remain.")}`
                          : "";
                      if (window.confirm(`${t("Delete this proxy node?")}${warning}`))
                        void mutate(`/nodes/${encodeURIComponent(node.id)}`, undefined, "DELETE");
                    }}
                  >
                    {t("Delete node")}
                  </Button>
                </div>
                {visibleCredentials.has(node.id) && credential && (
                  <div
                    className="grid w-full gap-3 border-t pt-3 sm:grid-cols-2"
                    data-testid="proxy-pool-node-credentials"
                  >
                    {(["username", "password", "cipher", "uuid"] as const).map((key) => (
                      <div key={key} className="space-y-1">
                        <Label htmlFor={`proxy-${node.id}-${key}`}>{t(credentialFieldLabels[key])}</Label>
                        <Input
                          id={`proxy-${node.id}-${key}`}
                          type="text"
                          autoComplete="off"
                          value={credential[key]}
                          readOnly={!editing}
                          onChange={(event) => setNodeCredential(node.id, key, event.target.value)}
                          disabled={busy || !editing}
                        />
                      </div>
                    ))}
                    {editing && (
                      <div className="flex gap-2 sm:col-span-2">
                        <Button size="sm" disabled={busy} onClick={() => void saveNodeCredentials(node.id)}>
                          {t("Save credentials")}
                        </Button>
                        <Button
                          size="sm"
                          variant="outline"
                          disabled={busy}
                          onClick={() => cancelNodeCredentialEdit(node.id)}
                        >
                          {t("Cancel")}
                        </Button>
                      </div>
                    )}
                  </div>
                )}
              </div>
            );
          })}
          {nodePageCount > 1 && (
            <div className="flex items-center justify-end gap-2 pt-2">
              <Button type="button" variant="outline" size="sm" disabled={currentNodePage === 0} onClick={() => setNodePage((page) => Math.max(0, page - 1))}>{t("Previous page")}</Button>
              <span className="text-muted-foreground text-xs">{t("Page {page} of {total}", { page: currentNodePage + 1, total: nodePageCount })}</span>
              <Button type="button" variant="outline" size="sm" disabled={currentNodePage + 1 >= nodePageCount} onClick={() => setNodePage((page) => Math.min(nodePageCount - 1, page + 1))}>{t("Next page")}</Button>
            </div>
          )}
        </CardContent>
      </Card>
      <details className="group rounded-xl border" data-testid="proxy-pool-advanced">
        <summary className="cursor-pointer p-4 font-medium">{t("Advanced settings and subscriptions")}</summary>
        <div className="space-y-6 p-4 pt-0">
          <Card>
            <CardHeader>
              <CardTitle>{t("Proxy pool settings")}</CardTitle>
              <CardDescription>
                {t(
                  "Leave mihomo empty for HTTP, HTTPS and SOCKS5 nodes. Other protocols require an installed executable. Saving never changes the macOS system proxy.",
                )}
              </CardDescription>
            </CardHeader>
            <CardContent>
              <form
                className="grid gap-4 sm:grid-cols-2"
                onSubmit={(e) => {
                  e.preventDefault();
                  void mutate("/config", settings, "PUT", true);
                }}
              >
                <div className="flex items-center justify-between gap-3 rounded-md border p-3">
                  <Label htmlFor="pool-auto">{t("Automatic proxy failover")}</Label>
                  <Switch
                    id="pool-auto"
                    data-testid="proxy-pool-auto"
                    checked={settings.auto}
                    onCheckedChange={(auto) => setSettings({ ...settings, auto })}
                    disabled={busy}
                  />
                </div>
                <div className="space-y-2 sm:col-span-2">
                  <Label htmlFor="pool-mihomo">{t("mihomo executable path")}</Label>
                  <Input
                    id="pool-mihomo"
                    value={settings.mihomo_path}
                    onChange={(e) => setSettings({ ...settings, mihomo_path: e.target.value })}
                    disabled={busy}
                    placeholder="/absolute/path/to/mihomo"
                    autoComplete="off"
                  />
                </div>
                <div className="space-y-2 sm:col-span-2">
                  <Label htmlFor="pool-health-url">{t("Health check URL")}</Label>
                  <Input
                    id="pool-health-url"
                    value={settings.health_url}
                    onChange={(e) => setSettings({ ...settings, health_url: e.target.value })}
                    disabled={busy}
                    type="url"
                    required
                  />
                </div>
                <div className="space-y-2">
                  <Label htmlFor="pool-health-interval">{t("Health interval (seconds)")}</Label>
                  <Input
                    id="pool-health-interval"
                    type="number"
                    min={10}
                    max={3600}
                    value={settings.health_interval_seconds}
                    onChange={(e) => setSettings({ ...settings, health_interval_seconds: Number(e.target.value) })}
                    disabled={busy}
                    required
                  />
                </div>
                <div className="space-y-2">
                  <Label htmlFor="pool-health-timeout">{t("Health timeout (milliseconds)")}</Label>
                  <Input
                    id="pool-health-timeout"
                    type="number"
                    min={100}
                    max={30000}
                    value={settings.health_timeout_ms}
                    onChange={(e) => setSettings({ ...settings, health_timeout_ms: Number(e.target.value) })}
                    disabled={busy}
                    required
                  />
                </div>
                <div className="space-y-2">
                  <Label htmlFor="pool-rotation">{t("Rotation interval (seconds, 0 disables)")}</Label>
                  <Input
                    id="pool-rotation"
                    type="number"
                    min={0}
                    max={86400}
                    value={settings.rotate_seconds}
                    onChange={(e) => setSettings({ ...settings, rotate_seconds: Number(e.target.value) })}
                    disabled={busy}
                    required
                  />
                </div>
                <div className="space-y-2">
                  <Label htmlFor="pool-exhaustion">{t("When all nodes fail")}</Label>
                  <Select
                    value={settings.exhaustion}
                    onValueChange={(exhaustion) => setSettings({ ...settings, exhaustion })}
                    disabled={busy}
                  >
                    <SelectTrigger id="pool-exhaustion">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="fail_closed">{t("Block outbound traffic")}</SelectItem>
                      <SelectItem value="keep_last">{t("Keep the last proxy")}</SelectItem>
                    </SelectContent>
                  </Select>
                </div>
                <div className="sm:col-span-2">
                  <Button type="submit" disabled={busy || !pool} data-testid="proxy-pool-save">
                    {t("Save proxy pool settings")}
                  </Button>
                </div>
              </form>
            </CardContent>
          </Card>

          <Card>
            <CardHeader>
              <CardTitle>{t("HTTPS subscriptions")}</CardTitle>
              <CardDescription>
                {t(
                  "Subscription URLs are encrypted and never returned. Refresh merges supported nodes without deleting existing entries.",
                )}
              </CardDescription>
            </CardHeader>
            <CardContent className="space-y-3">
              <div className="space-y-2">
                <Label htmlFor="pool-sub-name">{t("Subscription name")}</Label>
                <Input
                  id="pool-sub-name"
                  value={subscriptionName}
                  onChange={(e) => setSubscriptionName(e.target.value)}
                  disabled={busy}
                  maxLength={160}
                />
              </div>
              <div className="space-y-2">
                <Label htmlFor="pool-sub-url">{t("Private subscription URL")}</Label>
                <Input
                  id="pool-sub-url"
                  type="password"
                  autoComplete="new-password"
                  value={subscriptionURL}
                  onChange={(e) => setSubscriptionURL(e.target.value)}
                  disabled={busy}
                />
              </div>
              <Button
                disabled={busy || !pool || !subscriptionURL.trim()}
                onClick={() =>
                  void mutate("/subscriptions", { name: subscriptionName, url: subscriptionURL }).then((ok) => {
                    if (ok) {
                      setSubscriptionURL("");
                      setSubscriptionName("");
                    }
                  })
                }
              >
                {t("Fetch and add subscription")}
              </Button>
              {pool?.config.subscriptions.map((sub) => (
                <div
                  key={sub.id}
                  className="flex flex-wrap items-center justify-between gap-2 rounded-md border p-2 text-sm"
                >
                  <span>{sub.name || sub.id}</span>
                  <div className="flex gap-2">
                    <Button
                      variant="outline"
                      size="sm"
                      disabled={busy}
                      onClick={() => void mutate(`/subscriptions/${encodeURIComponent(sub.id)}/refresh`, {})}
                    >
                      {t("Refresh")}
                    </Button>
                    <Button
                      variant="ghost"
                      size="sm"
                      disabled={busy}
                      onClick={() => {
                        if (window.confirm(t("Remove this subscription? Imported nodes will be kept.")))
                          void mutate(`/subscriptions/${encodeURIComponent(sub.id)}`, undefined, "DELETE");
                      }}
                    >
                      {t("Remove")}
                    </Button>
                  </div>
                </div>
              ))}
            </CardContent>
          </Card>
          <Card>
            <CardHeader>
              <CardTitle>{t("Commercial gateway")}</CardTitle>
              <CardDescription>
                {t(
                  "Use {country} and {session} placeholders in gateway credentials. A session remains sticky until the next manual or automatic rotation.",
                )}
              </CardDescription>
            </CardHeader>
            <CardContent>
              <form
                className="grid gap-4 sm:grid-cols-3"
                onSubmit={(e) => {
                  e.preventDefault();
                  void mutate("/gateway", {
                    uri: gatewayURI,
                    country: gatewayCountry,
                    sticky_minutes: gatewaySticky,
                  }).then((ok) => {
                    if (ok) setGatewayURI("");
                  });
                }}
              >
                <div className="space-y-2 sm:col-span-3">
                  <Label htmlFor="pool-gateway-uri">{t("Gateway URI with credentials")}</Label>
                  <Input
                    id="pool-gateway-uri"
                    type="password"
                    autoComplete="new-password"
                    value={gatewayURI}
                    onChange={(e) => setGatewayURI(e.target.value)}
                    disabled={busy}
                    required
                  />
                </div>
                <div className="space-y-2">
                  <Label htmlFor="pool-country">{t("Country code (optional)")}</Label>
                  <Input
                    id="pool-country"
                    value={gatewayCountry}
                    onChange={(e) => setGatewayCountry(e.target.value)}
                    maxLength={2}
                    disabled={busy}
                  />
                </div>
                <div className="space-y-2">
                  <Label htmlFor="pool-sticky">{t("Sticky session (minutes)")}</Label>
                  <Input
                    id="pool-sticky"
                    type="number"
                    min={0}
                    max={1440}
                    value={gatewaySticky}
                    onChange={(e) => setGatewaySticky(Number(e.target.value))}
                    disabled={busy}
                    required
                  />
                </div>
                <div className="flex items-end">
                  <Button type="submit" disabled={busy || !pool}>
                    {t("Add gateway")}
                  </Button>
                </div>
              </form>
            </CardContent>
          </Card>
        </div>
      </details>
    </div>
  );
}
