"use client";

import * as React from "react";
import { Brain, ChevronLeft, ChevronRight, InfinityIcon, Plus, RefreshCw, Save, Trash2 } from "lucide-react";
import { toast } from "sonner";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { t, intlLocale } from "@/i18n";
import { api } from "@/lib/api";
import { memoryAPI, type MemoryEntry, type MemoryInput, type MemoryLearning, type MemorySettings, type MemoryUsage } from "@/lib/memory-api";
import type { LLMProfile } from "@/lib/types";

const kindLabels: Record<string,string> = {environment:"Environment experience",procedure:"Method experience",lesson:"Diagnostic experience",target:"Target note (original task only)"};
const statusLabels: Record<string,string> = {active:"Active",disabled:"Disabled",expired:"Expired",source_invalid:"Source invalidated"};
const learningLabels: Record<string,string> = {disabled:"Automatic learning is disabled",model_unavailable:"Learning model unavailable",waiting_stage:"Waiting for a completed stage",queued:"Learning stages queued",running:"Learning is running",budget_wait:"Waiting for learning budget",retry_wait:"Waiting for bounded retry",idle:"No stages waiting"};
const newNote = (): MemoryInput => ({title:"",content:"",kind:"lesson",status:"active",applicability:"",confidence:"unverified",target:"",tags:[],allowed_roles:[],origin_task_id:0,origin_conversation_id:0,agent_key:"",session_id:"",expires_at:null,never_expires:false});
const failed = (error:unknown) => t(error instanceof Error ? error.message : "Memory operation failed");
const selectClass = "h-9 rounded-md border bg-background px-3 text-sm";
const stamp = (raw?:string|null) => raw ? new Date(raw).toLocaleString(intlLocale) : "—";
const localExpiry = (raw?:string|null) => {
  if(!raw)return "";
  const date=new Date(raw);
  if(!Number.isFinite(date.getTime()))return "";
  const pad=(value:number)=>String(value).padStart(2,"0");
  return `${date.getFullYear()}-${pad(date.getMonth()+1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}:${pad(date.getSeconds())}`;
};

export default function MemoriesPage(){
  const [items,setItems] = React.useState<MemoryEntry[]>([]);
  const [total,setTotal] = React.useState(0);
  const [offset,setOffset] = React.useState(0);
  const [filters,setFilters] = React.useState({q:"",kind:"",status:""});
  const [query,setQuery] = React.useState(filters);
  const [settings,setSettings] = React.useState<MemorySettings|null>(null);
  const [learning,setLearning] = React.useState<MemoryLearning|null>(null);
  const [usage,setUsage] = React.useState<MemoryUsage[]>([]);
  const [profiles,setProfiles] = React.useState<LLMProfile[]>([]);
  const [edit,setEdit] = React.useState<MemoryInput|null>(null);
  const [editing,setEditing] = React.useState<MemoryEntry|null>(null);
  const [tagText,setTagText] = React.useState("");
  const [roleText,setRoleText] = React.useState("");
  const [task,setTask] = React.useState("0");
  const [cursor,setCursor] = React.useState("");
  const [historyProgress,setHistoryProgress] = React.useState("");
  const [busy,setBusy] = React.useState(false);
  const [loading,setLoading] = React.useState(false);
  const [error,setError] = React.useState("");
  const serial = React.useRef(0);
  const expiryInput = React.useRef<HTMLInputElement>(null);
  const focusExpiry = React.useRef(false);
  const load = React.useCallback(async()=>{
    const id=++serial.current;setLoading(true);setError("");
    try{
      const [list,current,status,audit,models] = await Promise.all([memoryAPI.list({...query,limit:20,offset}),memoryAPI.settings(),memoryAPI.learning(),memoryAPI.usage(),api.llmProfiles()]);
      if(id!==serial.current)return;
      setItems(list.items);setTotal(list.total);setSettings(current);setLearning(status);setUsage(audit.items);setProfiles(models);
    }catch(failure){if(id===serial.current)setError(failed(failure));}
    finally{if(id===serial.current)setLoading(false);}
  },[query,offset]);
  React.useEffect(()=>{void load();return()=>{serial.current++;};},[load]);
  async function action(run:()=>Promise<unknown>){setBusy(true);try{await run();await load();}catch(failure){toast.error(failed(failure));}finally{setBusy(false);}}
  React.useEffect(()=>{
    if(!edit||!focusExpiry.current)return;
    focusExpiry.current=false;
    expiryInput.current?.scrollIntoView({block:"center",behavior:"smooth"});
    if(!edit.never_expires)expiryInput.current?.focus({preventScroll:true});
  },[edit]);
  function open(entry:MemoryEntry|null,neverExpires?:boolean){
    setEditing(entry);setEdit(entry ? {title:entry.title,content:entry.content,kind:entry.kind,status:entry.status,applicability:entry.applicability,confidence:entry.confidence,target:entry.target,tags:entry.tags,allowed_roles:entry.allowed_roles,origin_task_id:entry.origin_task_id,origin_conversation_id:entry.origin_conversation_id,agent_key:entry.agent_key,session_id:entry.session_id,expires_at:entry.expires_at,never_expires:neverExpires??!entry.expires_at} : newNote());
    setTagText(entry?.tags.join(", ")??"");setRoleText(entry?.allowed_roles.join(", ")??"");
  }
  async function save(){
    if(!edit)return;
    const input={...edit,expires_at:edit.never_expires?null:edit.expires_at,tags:tagText.split(",").map(x=>x.trim()).filter(Boolean),allowed_roles:roleText.split(",").map(x=>x.trim()).filter(Boolean)};
    await action(async()=>{
      const saved=editing ? await memoryAPI.update(editing.id,{version:editing.version,title:input.title,content:input.content,kind:input.kind,status:input.status==="expired"?"active":input.status,applicability:input.applicability,confidence:input.confidence,target:input.target,tags:input.tags,allowed_roles:input.allowed_roles,expires_at:input.expires_at}) : await memoryAPI.create(input);
      open(saved);toast.success(t("Memory entry saved"));
    });
  }
  function editExpiry(entry:MemoryEntry){
    focusExpiry.current=true;
    open(entry,!!entry.expires_at);
  }
  async function remove(entry:MemoryEntry){
    if(!window.confirm(t("Delete this memory entry?")))return;
    await action(async()=>{
      await memoryAPI.remove(entry.id,entry.version);
      if(editing?.id===entry.id){setEdit(null);setEditing(null);}
      toast.success(t("Memory entry deleted"));
    });
  }
  return <div className="flex flex-col gap-4 p-4 lg:p-6">
    <div className="flex flex-wrap items-center justify-between gap-3"><div><h1 className="flex items-center gap-2 font-semibold text-2xl"><Brain className="size-6"/>{t("Experience and memory")}</h1><p className="mt-1 text-muted-foreground text-sm">{t("Managed experience with source, role, version and expiry checks")}</p></div><div className="flex gap-2"><Button variant="outline" disabled={loading} onClick={()=>void load()}><RefreshCw className="size-4"/>{t("Refresh")}</Button><Button onClick={()=>open(null)}><Plus className="size-4"/>{t("Add memory entry")}</Button></div></div>
    <p className="text-muted-foreground text-sm">{t("Memory is historical reference data. Current task facts, evidence and BaaRai execution rules remain authoritative.")}</p>
    {error&&<p role="alert" className="text-destructive text-sm">{error}</p>}
    {settings&&<Card><CardHeader><CardTitle>{t("Optional memory settings")}</CardTitle><CardDescription>{t("Recall, automatic extraction and global sharing start disabled. RSI lessons retain their existing mode.")}</CardDescription></CardHeader><CardContent className="space-y-4">
      <div className="flex flex-wrap gap-5">{([['enabled','Enable memory recall'],['auto_extract','Enable completed-stage learning'],['global_share','Share general experience across tasks']] as const).map(([key,label])=><div key={key} className="flex items-center gap-2"><Switch id={`memory-${key}`} checked={settings[key]} onCheckedChange={(value)=>setSettings({...settings,[key]:value})}/><Label htmlFor={`memory-${key}`}>{t(label)}</Label></div>)}</div>
      <div className="grid gap-3 md:grid-cols-3"><div><Label htmlFor="memory-profile">{t("Learning model profile")}</Label><select id="memory-profile" className={`${selectClass} w-full`} value={settings.profile_id} onChange={e=>setSettings({...settings,profile_id:Number(e.target.value)})}><option value={0}>{t("Current global model")}</option>{profiles.map(profile=><option key={profile.id} value={profile.id}>{profile.name} · {profile.model}</option>)}</select></div>
        {([['max_entries','Recall entry limit',1,10],['max_tokens','Recall byte budget',1024,2000],['max_jobs_per_hour','Learning calls per hour',1,60],['retention_days','Default retention days',1,3650]] as const).map(([key,label,min,max])=><div key={key}><Label htmlFor={`memory-${key}`}>{t(label)}</Label><Input id={`memory-${key}`} type="number" min={min} max={max} value={settings[key]} onChange={e=>setSettings({...settings,[key]:Number(e.target.value)})}/></div>)}</div>
      <p className="text-muted-foreground text-xs">{t("The byte budget includes the formatted memory block; existing RSI lesson content gets priority. Every extraction HTTP retry consumes the learning budget.")}</p>
      {!settings.model_available&&<p className="text-muted-foreground text-sm">{t("Learning model unavailable; stored memory remains searchable")}</p>}
      <Button disabled={busy} onClick={()=>void action(async()=>{await memoryAPI.saveSettings(settings);setCursor("");toast.success(t("Memory settings saved"));})}><Save className="size-4"/>{t("Save memory settings")}</Button>
    </CardContent></Card>}
    <Card><CardHeader><CardTitle>{t("Memory entries")}</CardTitle></CardHeader><CardContent>
      <form className="flex flex-wrap gap-2" onSubmit={e=>{e.preventDefault();setOffset(0);setQuery({...filters});}}><Input className="min-w-48 flex-1" aria-label={t("Memory query")} placeholder={t("Search title, content or tags")} value={filters.q} onChange={e=>setFilters({...filters,q:e.target.value})}/><select className={selectClass} aria-label={t("Memory kind")} value={filters.kind} onChange={e=>setFilters({...filters,kind:e.target.value})}><option value="">{t("All kinds")}</option>{Object.entries(kindLabels).map(([value,label])=><option key={value} value={value}>{t(label)}</option>)}</select><select className={selectClass} aria-label={t("Memory status")} value={filters.status} onChange={e=>setFilters({...filters,status:e.target.value})}><option value="">{t("All statuses")}</option>{Object.entries(statusLabels).map(([value,label])=><option key={value} value={value}>{t(label)}</option>)}</select><Button type="submit" disabled={loading}>{t("Search")}</Button></form>
      <div className="mt-4 overflow-x-auto"><table className="w-full text-left text-sm"><thead><tr className="border-b"><th className="p-2">{t("Title")}</th><th className="p-2">{t("Kind")}</th><th className="p-2">{t("Status")}</th><th className="p-2">{t("Source")}</th><th className="p-2">{t("Expiry")}</th><th className="p-2">{t("Actions")}</th></tr></thead><tbody>{items.map(entry=><tr className="border-b" key={entry.id}><td className="max-w-md p-2"><button className="text-left font-medium hover:underline" onClick={()=>open(entry)}>{entry.title}</button><p className="truncate text-muted-foreground text-xs">{entry.applicability}</p></td><td className="p-2">{t(kindLabels[entry.kind]??entry.kind)}</td><td className="p-2"><Badge variant="outline">{t(statusLabels[entry.status]??entry.status)}</Badge></td><td className="p-2 text-xs">{entry.automatic ? t("Learned") : t("Manual")} · {entry.source_kind} {entry.source_id}<p>{t("Task ID")} {entry.origin_task_id||"—"} · {t("Version")} {entry.version}</p></td><td className="p-2 text-xs">{entry.expires_at?stamp(entry.expires_at):t("Never expires")}</td><td className="p-2"><div className="flex flex-wrap gap-2"><Button size="sm" variant="outline" disabled={busy||!["active","disabled"].includes(entry.status)} onClick={()=>void action(async()=>{await memoryAPI.update(entry.id,{version:entry.version,status:entry.status==="active"?"disabled":"active"});})}>{entry.status==="active"?t("Disable"):t("Enable")}</Button><Button size="sm" variant="outline" disabled={busy||entry.status==="source_invalid"} onClick={()=>open(entry)}>{t("Edit")}</Button>{entry.status!=="source_invalid"&&<Button size="sm" variant="outline" disabled={busy} onClick={()=>editExpiry(entry)}><InfinityIcon className="size-4"/>{entry.expires_at?t("Never expire"):t("Set expiry")}</Button>}<Button size="sm" variant="destructive" disabled={busy} onClick={()=>void remove(entry)}><Trash2 className="size-4"/>{t("Delete")}</Button></div></td></tr>)}</tbody></table></div>
      {!loading&&items.length===0&&<p className="py-6 text-center text-muted-foreground text-sm">{t("No memory entries match these filters")}</p>}
      <div className="mt-3 flex items-center justify-between"><p className="text-muted-foreground text-xs">{t("{count} memory entries",{count:total})}</p><div className="flex gap-2"><Button size="sm" variant="outline" disabled={offset===0||loading} onClick={()=>setOffset(Math.max(0,offset-20))}><ChevronLeft className="size-4"/>{t("Previous")}</Button><Button size="sm" variant="outline" disabled={offset+20>=total||loading} onClick={()=>setOffset(offset+20)}>{t("Next")}<ChevronRight className="size-4"/></Button></div></div>
    </CardContent></Card>
    {edit&&<Card><CardHeader><CardTitle>{editing?t("Edit memory entry"):t("Add memory entry")}</CardTitle><CardDescription>{t("Edits preserve original provenance. Source-invalid automatic notes cannot be reactivated.")}</CardDescription></CardHeader><CardContent className="space-y-3">
      <div className="grid gap-3 md:grid-cols-2"><div><Label htmlFor="memory-title">{t("Title")}</Label><Input id="memory-title" value={edit.title} onChange={e=>setEdit({...edit,title:e.target.value})}/></div><div><Label htmlFor="memory-kind">{t("Memory kind")}</Label><select id="memory-kind" className={`${selectClass} w-full`} value={edit.kind} onChange={e=>setEdit({...edit,kind:e.target.value,target:e.target.value==="target"?edit.target:""})}>{Object.entries(kindLabels).map(([value,label])=><option key={value} value={value}>{t(label)}</option>)}</select></div>
        <div><Label htmlFor="memory-origin-task">{t("Origin task ID (0 = none)")}</Label><Input id="memory-origin-task" type="number" min={0} disabled={!!editing} value={edit.origin_task_id} onChange={e=>setEdit({...edit,origin_task_id:Number(e.target.value)})}/></div><div><Label htmlFor="memory-origin-conv">{t("Origin conversation ID (0 = none)")}</Label><Input id="memory-origin-conv" type="number" min={0} disabled={!!editing} value={edit.origin_conversation_id} onChange={e=>setEdit({...edit,origin_conversation_id:Number(e.target.value)})}/></div>
        {edit.kind==="target"&&<div><Label htmlFor="memory-target">{t("Target context")}</Label><Input id="memory-target" value={edit.target} onChange={e=>setEdit({...edit,target:e.target.value})}/></div>}
        <div><Label htmlFor="memory-tags">{t("Tags (comma separated)")}</Label><Input id="memory-tags" value={tagText} onChange={e=>setTagText(e.target.value)}/></div><div><Label htmlFor="memory-roles">{t("Allowed roles (empty = eligible roles)")}</Label><Input id="memory-roles" placeholder="worker, planner" value={roleText} onChange={e=>setRoleText(e.target.value)}/></div>
        <div className="space-y-2"><div className="flex items-center gap-2"><Switch id="memory-never-expires" checked={!!edit.never_expires} disabled={busy} onCheckedChange={value=>setEdit({...edit,never_expires:value})}/><Label htmlFor="memory-never-expires">{t("Never expire")}</Label></div><Label htmlFor="memory-expiry">{t("Expiry (local time)")}</Label><Input ref={expiryInput} id="memory-expiry" type="datetime-local" step={1} className="min-w-0 w-full" disabled={busy||edit.never_expires} value={localExpiry(edit.expires_at)} onChange={e=>setEdit({...edit,expires_at:e.target.value?new Date(e.target.value).toISOString():null})}/></div>
      </div><Label htmlFor="memory-applicability">{t("Applicability")}</Label><Textarea id="memory-applicability" value={edit.applicability} onChange={e=>setEdit({...edit,applicability:e.target.value})}/><Label htmlFor="memory-content">{t("Experience content")}</Label><Textarea id="memory-content" className="min-h-44" value={edit.content} onChange={e=>setEdit({...edit,content:e.target.value})}/>
      <p className="text-muted-foreground text-xs">{t("You can turn Never expire off at any time. Save applies expiry changes; Close discards them. New entries with a blank date otherwise use the default retention.")}</p>
      {editing&&<p className="text-muted-foreground text-xs">{t("Source")}: {editing.source_kind||t("Manual")} {editing.source_id} · {t("Evidence IDs")}: {editing.evidence_ids?.join(", ")||"—"} · {t("Reference reuses")}: {editing.use_count}</p>}
      <div className="flex flex-wrap gap-2"><Button disabled={busy||!edit.title.trim()||!edit.content.trim()||editing?.status==="source_invalid"||!!editing&& !edit.never_expires&&!edit.expires_at} onClick={()=>void save()}><Save className="size-4"/>{t("Save")}</Button><Button variant="outline" onClick={()=>{setEdit(null);setEditing(null);}}>{t("Close")}</Button>{editing&&<Button variant="destructive" disabled={busy} onClick={()=>void remove(editing)}><Trash2 className="size-4"/>{t("Delete")}</Button>}</div>
    </CardContent></Card>}
    <Card><CardHeader><CardTitle>{t("Learning progress")}</CardTitle><CardDescription>{t("Only completed task or intent stages are summarized. Raw traffic, transcripts and task instructions are not learning sources.")}</CardDescription></CardHeader><CardContent className="space-y-3">
      {learning&&<><Badge variant="outline">{t(learningLabels[learning.status]??learning.status)}</Badge><p className="text-sm">{t("Queued {queued} · running {running} · processed {processed} · stored entries {entries}",{queued:learning.queued,running:learning.running,processed:learning.processed,entries:learning.entry_count})}</p><p className="text-muted-foreground text-xs">{t("HTTP attempts {attempts}/{limit} this hour; retryable {retryable}, stopped {stopped}",{attempts:learning.attempts_last_hour,limit:learning.max_calls_per_hour,retryable:learning.retryable_failed,stopped:learning.stopped_failed})}</p>{learning.last_result&&<p className="text-muted-foreground text-xs">{t("Last outcome")}: {learning.last_result}</p>}</>}
      <div className="flex flex-wrap items-center gap-2"><Label htmlFor="memory-history-task">{t("History task ID (0 = all eligible stages)")}</Label><Input id="memory-history-task" className="w-36" value={task} inputMode="numeric" onChange={e=>{setTask(e.target.value);setCursor("");setHistoryProgress("");}}/><Button variant="outline" disabled={busy||!settings?.enabled||!settings.auto_extract||!/^\d+$/.test(task)} onClick={()=>void action(async()=>{const id=Number(task);if(!Number.isSafeInteger(id))throw new Error(t("Invalid task ID"));const progress=await memoryAPI.extract(id,cursor);setCursor(progress.next_cursor);setHistoryProgress(t("Scanned {scanned} stages; queued {queued}. Queueing does not mean learning has completed.",{scanned:progress.scanned,queued:progress.queued}));})}>{cursor?t("Scan next history batch"):t("Queue history review")}</Button></div>
      {historyProgress&&<p className="text-muted-foreground text-sm">{historyProgress}</p>}
      <p className="text-muted-foreground text-xs">{t("Saved, empty, rejected and failed outcomes remain distinct. Use Refresh to inspect current progress.")}</p>
    </CardContent></Card>
    <Card><CardHeader><CardTitle>{t("Recent memory admissions")}</CardTitle><CardDescription>{t("Admission records identify exact revisions selected before HTTP; an admitted in-flight request cannot be recalled.")}</CardDescription></CardHeader><CardContent><div className="overflow-x-auto"><table className="w-full text-left text-sm"><thead><tr className="border-b"><th className="p-2">{t("Time")}</th><th className="p-2">{t("Memory ID / version")}</th><th className="p-2">{t("Task ID")}</th><th className="p-2">{t("Role")}</th></tr></thead><tbody>{usage.map(row=><tr className="border-b" key={row.id}><td className="p-2">{stamp(row.created_at)}</td><td className="p-2">{row.entry_id} / {row.entry_version}</td><td className="p-2">{row.task_id||"—"}</td><td className="p-2">{row.agent_key}</td></tr>)}</tbody></table></div></CardContent></Card>
  </div>;
}
