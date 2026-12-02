"use client";

import * as React from "react";
import { http } from "@/lib/api";
import { t } from "@/i18n";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { useQueryState } from "@/hooks/use-query-state";
import { auth } from "@/lib/auth";

type Listener = {
  id: number;
  name: string;
  kind: string;
  bind_host: string;
  bind_port: number;
  path: string;
  envelope: string;
  status: string;
  last_error: string;
};
type ControlSession = {
  id: number;
  listener_id: number;
  hostname: string;
  username: string;
  os: string;
  status: string;
  last_check_in: string;
};
type ControlTask = {
  id: number;
  task_type: string;
  status: string;
  result_text: string;
  error: string;
  approval_status: string;
};
type VPS = {
  id: number;
  version: number;
  kind: string;
  label: string;
  host: string;
  port: number;
  user: string;
  note: string;
  enabled: boolean;
  prefer_callback: boolean;
  prefer_egress: boolean;
  socks_user: string;
  host_key_sha256: string;
  has_key: boolean;
  has_password: boolean;
  has_socks_password: boolean;
};
const send = <T,>(path: string, value: unknown, method = "POST") =>
  http<T>(path, { method, body: JSON.stringify(value) });
const freshVPS = (): VPS => ({
  id: 0,
  version: 0,
  kind: "ssh",
  label: "",
  host: "",
  port: 22,
  user: "root",
  note: "",
  enabled: true,
  prefer_callback: false,
  prefer_egress: false,
  socks_user: "",
  host_key_sha256: "",
  has_key: false,
  has_password: false,
  has_socks_password: false,
});
function ControlPage() {
  const [tab, setTab] = useQueryState("tab", "listeners", ["listeners", "sessions", "vps"]);
  const [listeners, setListeners] = React.useState<Listener[]>([]);
  const [sessions, setSessions] = React.useState<ControlSession[]>([]);
  const [hosts, setHosts] = React.useState<VPS[]>([]);
  const [busy, setBusy] = React.useState(false);
  const [error, setError] = React.useState("");
  const [listener, setListener] = React.useState({
    name: "",
    kind: "http_beacon",
    bind_host: "127.0.0.1",
    bind_port: 18891,
    path: "/updates/check",
    envelope: "gcm",
  });
  const [payload, setPayload] = React.useState("");
  const [callback, setCallback] = React.useState("");
  const [platform, setPlatform] = React.useState("darwin");
  const [session, setSession] = React.useState("");
  const [tasks, setTasks] = React.useState<ControlTask[]>([]);
  const [taskType, setTaskType] = React.useState("shell");
  const [command, setCommand] = React.useState("");
  const [path, setPath] = React.useState("");
  const [upload, setUpload] = React.useState("");
  const [seconds, setSeconds] = React.useState(5);
  const [vps, setVPS] = React.useState<VPS>(freshVPS);
  const [password, setPassword] = React.useState("");
  const [privateKey, setPrivateKey] = React.useState("");
  const [socksPassword, setSocksPassword] = React.useState("");
  const [clearSecrets, setClearSecrets] = React.useState(false);
  const [vpsCommand, setVPSCommand] = React.useState("");
  const [vpsOutput, setVPSOutput] = React.useState("");
  const [egressNotice, setEgressNotice] = React.useState("");
  const savedVPS = hosts.find((row) => row.id === vps.id);
  const vpsEdited = !savedVPS || JSON.stringify(savedVPS) !== JSON.stringify(vps) || !!password || !!privateKey || !!socksPassword || clearSecrets;
  const load = React.useCallback(async () => {
    const [l, s, v] = await Promise.all([
      http<{ items: Listener[] }>("/c2/listeners"),
      http<{ items: ControlSession[] }>("/c2/sessions"),
      http<{ items: VPS[] }>("/vps"),
    ]);
    setListeners(l.items);
    setSessions(s.items);
    setHosts(v.items);
  }, []);
  async function action(run: () => Promise<void>) {
    setBusy(true);
    setError("");
    try {
      await run();
    } catch (err) {
      setError(err instanceof Error ? t(err.message) : String(err));
    } finally {
      setBusy(false);
    }
  }
  React.useEffect(() => {
    void load().catch((err) => setError(String(err)));
  }, [load]);
  async function chat(kind: string, id: number) {
    const r = await send<{conversation_id:number}>(`/remote-conversations/${kind}/${id}`, {agent_key:"pentest"});
    window.location.assign(`/chat?c=${r.conversation_id}`);
  }
  async function results(id: string) {
    const r = await http<{ items: ControlTask[] }>(`/c2/tasks?session_id=${encodeURIComponent(id)}`);
    setTasks(r.items);
  }
  async function uploadFile(file?: File) {
    if (!file) return;
    if (file.size > 2 * 1024 * 1024) throw new Error(t("File must not exceed 2 MiB"));
    let binary = "";
    for (const byte of new Uint8Array(await file.arrayBuffer())) binary += String.fromCharCode(byte);
    setUpload(btoa(binary));
  }
  async function download(id: number) {
    const token = auth.getToken();
    const r = await fetch(`/api/c2/files/${id}/download`, {
      headers: token ? { Authorization: `Bearer ${token}` } : {},
    });
    if (!r.ok) throw new Error(t("File download failed"));
    const url = URL.createObjectURL(await r.blob());
    const a = document.createElement("a");
    a.href = url;
    a.download = `control-file-${id}.bin`;
    a.click();
    URL.revokeObjectURL(url);
  }
  return (
    <div className="space-y-4 p-4 lg:p-6">
      <div className="flex items-center justify-between gap-2">
        <h1 className="font-semibold text-2xl">{t("Control channels and VPS")}</h1>
        <Button variant="outline" disabled={busy} onClick={() => void action(load)}>
          {t("Refresh")}
        </Button>
      </div>
      {error && (
        <p role="alert" className="text-destructive text-sm">
          {error}
        </p>
      )}
      {egressNotice && <p role="status" className="rounded-md border p-3 text-sm">{egressNotice}</p>}
      <Tabs value={tab} onValueChange={setTab}>
        <TabsList>
          <TabsTrigger value="listeners">{t("C2 listeners")}</TabsTrigger>
          <TabsTrigger value="sessions">{t("C2 sessions")}</TabsTrigger>
          <TabsTrigger value="vps">{t("Registered VPS hosts")}</TabsTrigger>
        </TabsList>
        <TabsContent value="listeners" className="space-y-4">
          <Card>
            <CardHeader>
              <CardTitle>{t("C2 listeners")}</CardTitle>
            </CardHeader>
            <CardContent className="space-y-3">
              {listeners.map((row) => (
                <div key={row.id} className="space-y-2 rounded-md border p-3">
                  <p className="font-medium">
                    #{row.id} {row.name} · {row.status}
                  </p>
                  <p className="text-muted-foreground text-sm">
                    {row.kind} · {row.bind_host}:{row.bind_port}
                    {row.path} · {row.envelope}
                  </p>
                  {row.last_error && <p className="text-destructive text-sm">{row.last_error}</p>}
                  <div className="flex flex-wrap gap-2">
                    {["start", "stop"].map((operation) => (
                      <Button
                        key={operation}
                        size="sm"
                        variant="outline"
                        disabled={busy}
                        onClick={() =>
                          void action(async () => {
                            await send(`/c2/listeners/${row.id}/${operation}`, {});
                            await load();
                          })
                        }
                      >
                        {operation === "start" ? t("Start listener") : t("Stop listener")}
                      </Button>
                    ))}
                    <Button
                      variant="outline"
                      size="sm"
                      disabled={busy}
                      onClick={() =>
                        void action(async () => {
                          const r = await http<{ script: string }>(
                            `/c2/listeners/${row.id}/payload?os=${platform}&host=${encodeURIComponent(callback || row.bind_host)}`,
                          );
                          setPayload(r.script);
                        })
                      }
                    >
                      {t("Generate client")}
                    </Button>
                    <Button
                      variant="destructive"
                      size="sm"
                      disabled={busy}
                      onClick={() => {
                        if (window.confirm(t("Delete this C2 listener?")))
                          void action(async () => {
                            await http(`/c2/listeners/${row.id}`, { method: "DELETE" });
                            await load();
                          });
                      }}
                    >
                      {t("Delete")}
                    </Button>
                  </div>
                </div>
              ))}
              <div className="grid gap-3 md:grid-cols-2">
                <div>
                  <Label htmlFor="control-callback">{t("Callback host")}</Label>
                  <Input id="control-callback" value={callback} onChange={(e) => setCallback(e.target.value)} />
                </div>
                <div>
                  <Label>{t("Client platform")}</Label>
                  <Select value={platform} onValueChange={setPlatform}>
                    <SelectTrigger>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="darwin">macOS</SelectItem>
                      <SelectItem value="linux">Linux</SelectItem>
                      <SelectItem value="windows">Windows</SelectItem>
                    </SelectContent>
                  </Select>
                </div>
              </div>
              {payload && (
                <>
                  <Label>{t("Generated client source")}</Label>
                  <Textarea readOnly className="min-h-80 font-mono text-xs" value={payload} />
                  <Button
                    variant="outline"
                    onClick={() => {
                      const url = URL.createObjectURL(new Blob([payload], { type: "text/plain" }));
                      const a = document.createElement("a");
                      a.href = url;
                      a.download = platform === "windows" ? "control-client.ps1" : "control-client.py";
                      a.click();
                      URL.revokeObjectURL(url);
                    }}
                  >
                    {t("Download client source")}
                  </Button>
                </>
              )}
            </CardContent>
          </Card>
          <Card>
            <CardHeader>
              <CardTitle>{t("Create C2 listener")}</CardTitle>
            </CardHeader>
            <CardContent>
              <fieldset disabled={busy} className="space-y-3">
                <div className="grid gap-3 md:grid-cols-3">
                  {[
                    ["name", "Name"],
                    ["bind_host", "Bind host"],
                    ["path", "Beacon path"],
                  ].map(([key, label]) => (
                    <div key={key}>
                      <Label>{t(label)}</Label>
                      <Input
                        value={listener[key as "name" | "bind_host" | "path"]}
                        onChange={(e) => setListener({ ...listener, [key]: e.target.value })}
                      />
                    </div>
                  ))}
                  <div>
                    <Label>{t("Port")}</Label>
                    <Input
                      type="number"
                      min={1}
                      max={65535}
                      value={listener.bind_port}
                      onChange={(e) => setListener({ ...listener, bind_port: Number(e.target.value) })}
                    />
                  </div>
                  <Select value={listener.kind} onValueChange={(kind) => setListener({ ...listener, kind })}>
                    <SelectTrigger>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="http_beacon">HTTP</SelectItem>
                      <SelectItem value="tcp_reverse">TCP</SelectItem>
                    </SelectContent>
                  </Select>
                  <Select
                    value={listener.envelope}
                    onValueChange={(envelope) => setListener({ ...listener, envelope })}
                  >
                    <SelectTrigger>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="gcm">AES-GCM</SelectItem>
                      <SelectItem value="cbc-hmac">AES-CBC + HMAC</SelectItem>
                      <SelectItem value="auto">Auto</SelectItem>
                    </SelectContent>
                  </Select>
                </div>
                <Button
                  disabled={!listener.name.trim()}
                  onClick={() =>
                    void action(async () => {
                      await send("/c2/listeners", listener);
                      await load();
                    })
                  }
                >
                  {t("Create stopped listener")}
                </Button>
              </fieldset>
            </CardContent>
          </Card>
        </TabsContent>
        <TabsContent value="sessions" className="space-y-4">
          <Card>
            <CardHeader>
              <CardTitle>{t("C2 sessions")}</CardTitle>
            </CardHeader>
            <CardContent className="space-y-3">
              <Select
                value={session}
                onValueChange={(id) => {
                  setSession(id);
                  void action(() => results(id));
                }}
              >
                <SelectTrigger>
                  <SelectValue placeholder={t("Select C2 session")} />
                </SelectTrigger>
                <SelectContent>
                  {sessions.map((row) => (
                    <SelectItem key={row.id} value={String(row.id)}>
                      #{row.id} {row.hostname} · {row.username} · {row.os} · {row.status}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
              <fieldset disabled={busy || !session} className="space-y-3">
                <Label>{t("Task type")}</Label>
                <Select value={taskType} onValueChange={setTaskType}>
                  <SelectTrigger>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {["shell", "sleep", "upload", "download", "exit", "kill", "persist", "selfdel"].map((kind) => (
                      <SelectItem key={kind} value={kind}>
                        {kind}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
                {taskType === "shell" && (
                  <>
                    <Label>{t("Command")}</Label>
                    <Textarea value={command} onChange={(e) => setCommand(e.target.value)} />
                  </>
                )}
                {taskType === "sleep" && (
                  <Input
                    type="number"
                    min={1}
                    max={3600}
                    value={seconds}
                    onChange={(e) => setSeconds(Number(e.target.value))}
                  />
                )}{" "}
                {["upload", "download"].includes(taskType) && (
                  <>
                    <Label>{t("Remote file path")}</Label>
                    <Input value={path} onChange={(e) => setPath(e.target.value)} />
                  </>
                )}
                {taskType === "upload" && (
                  <Input
                    type="file"
                    onChange={(e) => {
                      void uploadFile(e.target.files?.[0]).catch((err) => setError(String(err)));
                      e.target.value = "";
                    }}
                  />
                )}
                <Button
                  onClick={() =>
                    void action(async () => {
                      await send(`/c2/sessions/${session}/tasks`, {
                        type: taskType,
                        command,
                        path,
                        data: upload,
                        seconds,
                        source: "manual",
                      });
                      await results(session);
                    })
                  }
                >
                  {t("Queue session task")}
                </Button>
                <Button variant="outline" onClick={() => void action(() => results(session))}>
                  {t("Refresh results")}
                </Button>
                <Button variant="outline" disabled={!session || busy} onClick={()=>void action(()=>chat("c2",Number(session)))}>{t("Start bound conversation")}</Button>
                <Button
                  variant="outline"
                  onClick={() =>
                    void action(async () => {
                      const r = await http<{ items: { id: number; remote_path: string }[] }>(
                        `/c2/sessions/${session}/files`,
                      );
                      for (const file of r.items) await download(file.id);
                    })
                  }
                >
                  {t("Download received files")}
                </Button>
              </fieldset>
              {tasks.map((row) => (
                <div key={row.id} className="space-y-2 rounded-md border p-3">
                  <p className="font-medium">
                    #{row.id} {row.task_type} · {row.status}
                  </p>
                  {row.result_text && (
                    <pre className="max-h-64 overflow-auto whitespace-pre-wrap break-words text-sm">
                      {row.result_text}
                    </pre>
                  )}
                  {row.error && <p className="text-destructive text-sm">{row.error}</p>}
                  {["queued", "awaiting_approval"].includes(row.status) && (
                    <Button
                      size="sm"
                      variant="outline"
                      disabled={busy}
                      onClick={() =>
                        void action(async () => {
                          await send(`/c2/tasks/${row.id}/cancel`, {});
                          await results(session);
                        })
                      }
                    >
                      {t("Cancel task")}
                    </Button>
                  )}
                </div>
              ))}
            </CardContent>
          </Card>
        </TabsContent>
        <TabsContent value="vps" className="space-y-4">
          <Card>
            <CardHeader>
              <CardTitle>{t("Registered VPS hosts")}</CardTitle>
              <CardDescription>
                {t(
                  "Credentials are stored with the native secret key. Changing a destination requires new credentials or explicit clearing.",
                )}
              </CardDescription>
            </CardHeader>
            <CardContent className="space-y-3">
              <div className="flex flex-wrap gap-2">
                <Button
                  variant="outline"
                  onClick={() => {
                    setVPS(freshVPS());
                    setPassword("");
                    setPrivateKey("");
                    setSocksPassword("");
                    setClearSecrets(false);
                  }}
                >
                  {t("New VPS host")}
                </Button>
                {hosts.map((row) => (
                  <Button
                    key={row.id}
                    variant={row.id === vps.id ? "default" : "outline"}
                    onClick={() => {
                      setVPS(row);
                      setPassword("");
                      setPrivateKey("");
                      setSocksPassword("");
                      setClearSecrets(false);
                    }}
                  >
                    {row.label || row.host}
                  </Button>
                ))}
              </div>
              <fieldset disabled={busy} className="space-y-3">
                <div className="grid gap-3 md:grid-cols-2">
                  {[
                    ["label", "Name"],
                    ["host", "Host"],
                    ["user", "SSH user"],
                    ["host_key_sha256", "SSH host key fingerprint"],
                  ].map(([key, label]) => (
                    <div key={key}>
                      <Label>{t(label)}</Label>
                      <Input
                        value={vps[key as "label" | "host" | "user" | "host_key_sha256"]}
                        onChange={(e) => setVPS({ ...vps, [key]: e.target.value })}
                      />
                    </div>
                  ))}
                  <div>
                    <Label>{t("Port")}</Label>
                    <Input
                      type="number"
                      min={1}
                      max={65535}
                      value={vps.port}
                      onChange={(e) => setVPS({ ...vps, port: Number(e.target.value) })}
                    />
                  </div>
                  <Select value={vps.kind} onValueChange={(kind) => setVPS({ ...vps, kind })}>
                    <SelectTrigger>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="ssh">SSH</SelectItem>
                      <SelectItem value="socks5">SOCKS5</SelectItem>
                    </SelectContent>
                  </Select>
                </div>
                <Label>{t("SSH password")}</Label>
                <Input
                  type="password"
                  autoComplete="new-password"
                  value={password}
                  placeholder={vps.has_password ? t("Stored; leave blank to keep") : ""}
                  onChange={(e) => setPassword(e.target.value)}
                />
                <Label>{t("SSH private key")}</Label>
                <Textarea
                  value={privateKey}
                  placeholder={vps.has_key ? t("Stored; leave blank to keep") : ""}
                  onChange={(e) => setPrivateKey(e.target.value)}
                />
                <Label>{t("SOCKS username")}</Label>
                <Input value={vps.socks_user} onChange={(e) => setVPS({ ...vps, socks_user: e.target.value })} />
                <Label>{t("SOCKS password")}</Label>
                <Input
                  type="password"
                  autoComplete="new-password"
                  value={socksPassword}
                  onChange={(e) => setSocksPassword(e.target.value)}
                />
                <label className="flex gap-2 text-sm">
                  <input type="checkbox" checked={clearSecrets} onChange={(e) => setClearSecrets(e.target.checked)} />
                  {t("Clear stored credentials")}
                </label>
                <label className="flex gap-2 text-sm">
                  <input
                    type="checkbox"
                    checked={vps.enabled}
                    onChange={(e) => setVPS({ ...vps, enabled: e.target.checked })}
                  />
                  {t("Enabled")}
                </label>
                <div className="flex flex-wrap gap-2">
                  <Button
                    disabled={!vps.host}
                    onClick={() =>
                      void action(async () => {
                        const saved = await send<VPS>(
                          vps.id ? `/vps/${vps.id}` : "/vps",
                          {
                            ...vps,
                            ...(clearSecrets
                              ? { ssh_password: "", ssh_key: "", socks_password: "" }
                              : {
                                  ...(password ? { ssh_password: password } : {}),
                                  ...(privateKey ? { ssh_key: privateKey } : {}),
                                  ...(socksPassword ? { socks_password: socksPassword } : {}),
                                }),
                          },
                          vps.id ? "PUT" : "POST",
                        );
                        setVPS(saved);
                        setPassword("");
                        setPrivateKey("");
                        setSocksPassword("");
                        setClearSecrets(false);
                        await load();
                      })
                    }
                  >
                    {t("Save")}
                  </Button>
                  <Button
                    variant="outline"
                    disabled={!vps.id || vps.kind !== "ssh"}
                    onClick={() =>
                      void action(async () =>
                        setVPSOutput(JSON.stringify(await send(`/vps/${vps.id}/check`, {}), null, 2)),
                      )
                    }
                  >
                    {t("Check SSH host")}
                  </Button>
                  {vps.kind === "socks5" && <Button
                    variant="outline"
                    data-testid="vps-use-egress"
                    disabled={busy || !vps.id || !vps.enabled || vpsEdited}
                    title={vpsEdited ? t("Save changes before using this SOCKS exit") : undefined}
                    onClick={() => {
                      if (window.confirm(t("Use this saved SOCKS host as the global target-traffic exit?"))) void action(async () => {
                        await send(`/vps/${vps.id}/use-egress`, { version: vps.version });
                        setEgressNotice(t("The global proxy now uses this saved SOCKS host. LLM and search proxies are unchanged."));
                      });
                    }}
                  >{t("Use as global exit")}</Button>}
                  {vps.id > 0 && (
                    <Button
                      variant="destructive"
                      onClick={() => {
                        if (window.confirm(t("Delete this VPS host?")))
                          void action(async () => {
                            await http(`/vps/${vps.id}?version=${vps.version}`, { method: "DELETE" });
                            setVPS(freshVPS());
                            await load();
                          });
                      }}
                    >
                      {t("Delete")}
                    </Button>
                  )}
                </div>
                <Button variant="outline" disabled={!vps.id || vps.kind!=="ssh" || busy} onClick={()=>void action(()=>chat("vps",vps.id))}>{t("Start bound conversation")}</Button>
                <Label>{t("Command on registered SSH host")}</Label>
                <Textarea value={vpsCommand} onChange={(e) => setVPSCommand(e.target.value)} />
                <Button
                  variant="outline"
                  disabled={!vps.id || !vpsCommand.trim() || vps.kind !== "ssh"}
                  onClick={() =>
                    void action(async () =>
                      setVPSOutput(JSON.stringify(await send(`/vps/${vps.id}/exec`, { command: vpsCommand }), null, 2)),
                    )
                  }
                >
                  {t("Execute on selected host")}
                </Button>
              </fieldset>
              {vpsOutput && (
                <pre className="max-h-80 overflow-auto whitespace-pre-wrap break-words text-sm">{vpsOutput}</pre>
              )}
            </CardContent>
          </Card>
        </TabsContent>
      </Tabs>
    </div>
  );
}
export default function Page() {
  return (
    <React.Suspense fallback={<p className="p-6">{t("Loading...")}</p>}>
      <ControlPage />
    </React.Suspense>
  );
}
