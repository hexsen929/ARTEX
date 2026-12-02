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

type PoolNode = { id: string; name: string; type: string; server: string; port: number; country?: string; sticky_minutes: number; credentials_set: boolean; disabled: boolean };
type PoolSettings = { enabled: boolean; auto: boolean; mihomo_path: string; health_url: string; health_interval_seconds: number; health_timeout_ms: number; rotate_seconds: number; exhaustion: string };
type PoolResponse = {
  config: PoolSettings & { pinned_id?: string; legacy_imported?: boolean; nodes: PoolNode[]; subscriptions: { id: string; name: string; url_set: boolean }[] };
  status: { requested_enabled: boolean; enabled: boolean; auto: boolean; backend?: string; state: string; error?: string; current_id?: string; pinned_id?: string; health: { id: string; checked_at?: string; healthy: boolean; delay_ms: number; failures: number }[] };
};

const initialSettings: PoolSettings = { enabled: false, auto: false, mihomo_path: "", health_url: "https://www.gstatic.com/generate_204", health_interval_seconds: 60, health_timeout_ms: 5000, rotate_seconds: 0, exhaustion: "fail_closed" };
const poolStateLabels: Record<string, string> = { disabled: "Disabled", ready: "Ready", exhausted: "No healthy proxy nodes", unavailable: "Proxy process unavailable" };

export default function ProxyPoolPage() {
  const [pool, setPool] = React.useState<PoolResponse | null>(null);
  const [settings, setSettings] = React.useState<PoolSettings>(initialSettings);
  const [busy, setBusy] = React.useState(false);
  const [error, setError] = React.useState("");
  const [content, setContent] = React.useState("");
  const [subscriptionName, setSubscriptionName] = React.useState("");
  const [subscriptionURL, setSubscriptionURL] = React.useState("");
  const [gatewayURI, setGatewayURI] = React.useState("");
  const [gatewayCountry, setGatewayCountry] = React.useState("");
  const [gatewaySticky, setGatewaySticky] = React.useState(10);

  const refresh = React.useCallback(async (resetForm = false) => {
    const next = await http<PoolResponse>("/proxy-pool");
    setPool(next); setError("");
    if (resetForm) {
      const c = next.config;
      setSettings({ enabled: c.enabled, auto: c.auto, mihomo_path: c.mihomo_path, health_url: c.health_url, health_interval_seconds: c.health_interval_seconds, health_timeout_ms: c.health_timeout_ms, rotate_seconds: c.rotate_seconds, exhaustion: c.exhaustion });
    }
  }, []);

  React.useEffect(() => { void refresh(true).catch((e: Error) => setError(e.message)); }, [refresh]);
  React.useEffect(() => {
    if (busy) return;
    const timer = window.setInterval(() => { if (document.visibilityState === "visible") void refresh().catch((e: Error) => setError(e.message)); }, 10000);
    return () => window.clearInterval(timer);
  }, [refresh, busy]);

  const mutate = async (path: string, body?: unknown, method = "POST", resetForm = false) => {
    setBusy(true);
    try {
      const result = await http<PoolResponse>(`/proxy-pool${path}`, { method, ...(body === undefined ? {} : { body: JSON.stringify(body) }) });
      setPool(result); setError("");
      if (path === "/control") setSettings((current) => ({ ...current, auto: result.config.auto }));
      if (resetForm) await refresh(true);
      toast.success(t("Proxy pool updated"));
      return true;
    } catch (e) {
      toast.error((e as Error).message);
      await refresh().catch(() => undefined);
      return false;
    } finally { setBusy(false); }
  };
  const control = (action: string, node_id?: string) => void mutate("/control", { action, node_id });
  const running = !!pool?.status.enabled;

  return (
    <div className="mx-auto flex w-full max-w-6xl flex-col gap-6 p-4 md:p-6" data-testid="proxy-pool-page">
      <div>
        <h1 className="text-2xl font-semibold">{t("HTTP / SOCKS proxy pool")}</h1>
        <p className="text-muted-foreground mt-1 text-sm">{t("Manage HTTP, HTTPS and SOCKS5 exits without another proxy engine. SS, Trojan and VLESS nodes use an installed mihomo. Disabling the pool restores your single global proxy.")}</p>
        <Link href="/system/settings#global-proxy" className="mt-2 inline-block text-sm text-primary hover:underline">{t("Open single global proxy settings")}</Link>
      </div>
      {pool?.config.legacy_imported && <p role="status" className="rounded-md border p-3 text-sm" data-testid="proxy-pool-legacy-imported">{t("Your previous HTTP / SOCKS proxy list has been carried over. Existing disabled states are preserved.")}</p>}
      {error && <div role="alert" className="border-destructive/50 text-destructive rounded-md border p-3 text-sm">{error}</div>}

      <Card>
        <CardHeader>
          <CardTitle>{t("Proxy pool status")}</CardTitle>
          <CardDescription>{pool ? t(poolStateLabels[pool.status.state] ?? "Proxy process unavailable") : t("Loading...")}</CardDescription>
        </CardHeader>
        <CardContent className="space-y-4">
          {pool?.status.error && <p role="alert" className="text-destructive text-sm">{pool.status.error}</p>}
          <p className="text-muted-foreground text-sm">{t("Healthy nodes")}: {pool?.status.health.filter((h) => h.healthy).length ?? 0} / {pool?.config.nodes.filter((n) => !n.disabled).length ?? 0} · {t("Current node")}: {pool?.config.nodes.find((n) => n.id === pool.status.current_id)?.name ?? "—"}</p>
          {pool?.status.backend && <p className="text-muted-foreground text-xs">{pool.status.backend === "native" ? t("HTTP / SOCKS runtime: built in") : t("Proxy runtime: mihomo")}</p>}
          <div className="flex flex-wrap gap-2">
            <Button variant="outline" disabled={busy || !running} onClick={() => control("check")} data-testid="proxy-pool-check">{t("Check proxy health")}</Button>
            <Button variant="outline" disabled={busy || !running || !!pool?.status.pinned_id} onClick={() => control("rotate")} data-testid="proxy-pool-rotate">{t("Rotate proxy")}</Button>
            <Button variant="outline" disabled={busy || !running} onClick={() => control(pool?.status.auto ? "auto_off" : "auto_on")}>{pool?.status.auto ? t("Pause automatic switching") : t("Enable automatic switching")}</Button>
          </div>
          <p className="text-muted-foreground text-xs">{t("An unavailable enabled pool blocks outbound traffic. It never silently uses a direct route.")}</p>
        </CardContent>
      </Card>

      <Card>
        <CardHeader><CardTitle>{t("Proxy pool settings")}</CardTitle><CardDescription>{t("Leave mihomo empty for HTTP, HTTPS and SOCKS5 nodes. Other protocols require an installed executable. Saving never changes the macOS system proxy.")}</CardDescription></CardHeader>
        <CardContent>
          <form className="grid gap-4 sm:grid-cols-2" onSubmit={(e) => { e.preventDefault(); void mutate("/config", settings, "PUT", true); }}>
            <div className="flex items-center justify-between gap-3 rounded-md border p-3"><Label htmlFor="pool-enabled">{t("Enable managed proxy pool")}</Label><Switch id="pool-enabled" data-testid="proxy-pool-enable" checked={settings.enabled} onCheckedChange={(enabled) => setSettings({ ...settings, enabled })} disabled={busy} /></div>
            <div className="flex items-center justify-between gap-3 rounded-md border p-3"><Label htmlFor="pool-auto">{t("Automatic proxy failover")}</Label><Switch id="pool-auto" data-testid="proxy-pool-auto" checked={settings.auto} onCheckedChange={(auto) => setSettings({ ...settings, auto })} disabled={busy} /></div>
            <div className="space-y-2 sm:col-span-2"><Label htmlFor="pool-mihomo">{t("mihomo executable path")}</Label><Input id="pool-mihomo" value={settings.mihomo_path} onChange={(e) => setSettings({ ...settings, mihomo_path: e.target.value })} disabled={busy} placeholder="/absolute/path/to/mihomo" autoComplete="off" /></div>
            <div className="space-y-2 sm:col-span-2"><Label htmlFor="pool-health-url">{t("Health check URL")}</Label><Input id="pool-health-url" value={settings.health_url} onChange={(e) => setSettings({ ...settings, health_url: e.target.value })} disabled={busy} type="url" required /></div>
            <div className="space-y-2"><Label htmlFor="pool-health-interval">{t("Health interval (seconds)")}</Label><Input id="pool-health-interval" type="number" min={10} max={3600} value={settings.health_interval_seconds} onChange={(e) => setSettings({ ...settings, health_interval_seconds: Number(e.target.value) })} disabled={busy} required /></div>
            <div className="space-y-2"><Label htmlFor="pool-health-timeout">{t("Health timeout (milliseconds)")}</Label><Input id="pool-health-timeout" type="number" min={100} max={30000} value={settings.health_timeout_ms} onChange={(e) => setSettings({ ...settings, health_timeout_ms: Number(e.target.value) })} disabled={busy} required /></div>
            <div className="space-y-2"><Label htmlFor="pool-rotation">{t("Rotation interval (seconds, 0 disables)")}</Label><Input id="pool-rotation" type="number" min={0} max={86400} value={settings.rotate_seconds} onChange={(e) => setSettings({ ...settings, rotate_seconds: Number(e.target.value) })} disabled={busy} required /></div>
            <div className="space-y-2"><Label htmlFor="pool-exhaustion">{t("When all nodes fail")}</Label><Select value={settings.exhaustion} onValueChange={(exhaustion) => setSettings({ ...settings, exhaustion })} disabled={busy}><SelectTrigger id="pool-exhaustion"><SelectValue /></SelectTrigger><SelectContent><SelectItem value="fail_closed">{t("Block outbound traffic")}</SelectItem><SelectItem value="keep_last">{t("Keep the last proxy")}</SelectItem></SelectContent></Select></div>
            <div className="sm:col-span-2"><Button type="submit" disabled={busy || !pool} data-testid="proxy-pool-save">{t("Save proxy pool settings")}</Button></div>
          </form>
        </CardContent>
      </Card>

      <div className="grid gap-6 lg:grid-cols-2">
        <Card>
          <CardHeader><CardTitle>{t("Import proxy nodes")}</CardTitle><CardDescription>{t("Paste Clash YAML or HTTP(S), SOCKS5, SS, Trojan and VLESS links. Existing node IDs and credentials are preserved.")}</CardDescription></CardHeader>
          <CardContent className="space-y-3">
            <Label htmlFor="pool-node-content">{t("Proxy subscription content")}</Label>
            <Textarea id="pool-node-content" data-testid="proxy-pool-import-content" value={content} onChange={(e) => setContent(e.target.value)} rows={6} disabled={busy} autoComplete="off" spellCheck={false} />
            <Button disabled={busy || !pool || !content.trim()} data-testid="proxy-pool-import" onClick={() => void mutate("/import", { content }).then((ok) => { if (ok) setContent(""); })}>{t("Import nodes")}</Button>
          </CardContent>
        </Card>
        <Card>
          <CardHeader><CardTitle>{t("HTTPS subscriptions")}</CardTitle><CardDescription>{t("Subscription URLs are encrypted and never returned. Refresh merges supported nodes without deleting existing entries.")}</CardDescription></CardHeader>
          <CardContent className="space-y-3">
            <div className="space-y-2"><Label htmlFor="pool-sub-name">{t("Subscription name")}</Label><Input id="pool-sub-name" value={subscriptionName} onChange={(e) => setSubscriptionName(e.target.value)} disabled={busy} maxLength={160} /></div>
            <div className="space-y-2"><Label htmlFor="pool-sub-url">{t("Private subscription URL")}</Label><Input id="pool-sub-url" type="password" autoComplete="new-password" value={subscriptionURL} onChange={(e) => setSubscriptionURL(e.target.value)} disabled={busy} /></div>
            <Button disabled={busy || !pool || !subscriptionURL.trim()} onClick={() => void mutate("/subscriptions", { name: subscriptionName, url: subscriptionURL }).then((ok) => { if (ok) { setSubscriptionURL(""); setSubscriptionName(""); } })}>{t("Fetch and add subscription")}</Button>
            {pool?.config.subscriptions.map((sub) => <div key={sub.id} className="flex flex-wrap items-center justify-between gap-2 rounded-md border p-2 text-sm"><span>{sub.name || sub.id}</span><div className="flex gap-2"><Button variant="outline" size="sm" disabled={busy} onClick={() => void mutate(`/subscriptions/${encodeURIComponent(sub.id)}/refresh`, {})}>{t("Refresh")}</Button><Button variant="ghost" size="sm" disabled={busy} onClick={() => { if (window.confirm(t("Remove this subscription? Imported nodes will be kept."))) void mutate(`/subscriptions/${encodeURIComponent(sub.id)}`, undefined, "DELETE"); }}>{t("Remove")}</Button></div></div>)}
          </CardContent>
        </Card>
      </div>

      <Card>
        <CardHeader><CardTitle>{t("Commercial gateway")}</CardTitle><CardDescription>{t("Use {country} and {session} placeholders in gateway credentials. A session remains sticky until the next manual or automatic rotation.")}</CardDescription></CardHeader>
        <CardContent>
          <form className="grid gap-4 sm:grid-cols-3" onSubmit={(e) => { e.preventDefault(); void mutate("/gateway", { uri: gatewayURI, country: gatewayCountry, sticky_minutes: gatewaySticky }).then((ok) => { if (ok) setGatewayURI(""); }); }}>
            <div className="space-y-2 sm:col-span-3"><Label htmlFor="pool-gateway-uri">{t("Gateway URI with credentials")}</Label><Input id="pool-gateway-uri" type="password" autoComplete="new-password" value={gatewayURI} onChange={(e) => setGatewayURI(e.target.value)} disabled={busy} required /></div>
            <div className="space-y-2"><Label htmlFor="pool-country">{t("Country code (optional)")}</Label><Input id="pool-country" value={gatewayCountry} onChange={(e) => setGatewayCountry(e.target.value)} maxLength={2} disabled={busy} /></div>
            <div className="space-y-2"><Label htmlFor="pool-sticky">{t("Sticky session (minutes)")}</Label><Input id="pool-sticky" type="number" min={0} max={1440} value={gatewaySticky} onChange={(e) => setGatewaySticky(Number(e.target.value))} disabled={busy} required /></div>
            <div className="flex items-end"><Button type="submit" disabled={busy || !pool}>{t("Add gateway")}</Button></div>
          </form>
        </CardContent>
      </Card>

      <Card>
        <CardHeader><CardTitle>{t("Proxy nodes")}</CardTitle><CardDescription>{t("Credentials stay private. Pinning fixes the selected node; unpin before rotating.")}</CardDescription></CardHeader>
        <CardContent className="space-y-3">
          {pool?.config.nodes.length === 0 && <p className="text-muted-foreground text-sm">{t("No proxy nodes imported")}</p>}
          {pool?.config.nodes.map((node) => {
            const health = pool.status.health.find((h) => h.id === node.id);
            const pinned = pool.status.pinned_id === node.id;
            return <div key={node.id} className="flex flex-wrap items-center justify-between gap-3 rounded-md border p-3" data-testid="proxy-pool-node">
              <div className="min-w-0 space-y-1"><p className="font-medium break-all">{node.name} {pool.status.current_id === node.id && <span className="text-primary text-xs">{t("Current node")}</span>}</p><p className="text-muted-foreground text-xs break-all">{node.type} · {node.server}:{node.port} {node.country ? `· ${node.country.toUpperCase()}` : ""} · {health?.checked_at ? health.healthy ? `${health.delay_ms} ms` : t("Unhealthy") : t("Not checked")}{pinned ? ` · ${t("Pinned")}` : ""}</p></div>
              <div className="flex flex-wrap gap-2"><Button variant="outline" size="sm" disabled={busy} data-testid="proxy-pool-node-toggle" onClick={() => void mutate(`/nodes/${encodeURIComponent(node.id)}`, { disabled: !node.disabled }, "PUT")}>{node.disabled ? t("Enable proxy node") : t("Disable proxy node")}</Button><Button variant="outline" size="sm" disabled={busy || !running || (node.disabled && !pinned)} onClick={() => control(pinned ? "unpin" : "pin", node.id)}>{pinned ? t("Unpin proxy node") : t("Pin proxy node")}</Button><Button variant="ghost" size="sm" disabled={busy} onClick={() => { if (window.confirm(t("Delete this proxy node?"))) void mutate(`/nodes/${encodeURIComponent(node.id)}`, undefined, "DELETE"); }}>{t("Delete node")}</Button></div>
            </div>;
          })}
        </CardContent>
      </Card>
    </div>
  );
}
