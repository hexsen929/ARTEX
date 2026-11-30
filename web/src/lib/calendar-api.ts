import {http} from "@/lib/api";
export interface CalendarInput {
  version?:number;
  name:string;
  remark:string;
  enabled:boolean;
  timezone_mode:"beijing"|"system";
  schedule_type:"once"|"weekly";
  run_date:string;
  end_date:string;
  weekdays:number[];
  start_time:string;
  end_time:string;
  start_immediately:boolean;
  arm_paused:boolean;
  task_ids:number[];
}
export interface CalendarPlan extends Omit<CalendarInput,"arm_paused">{
  id:number;
  version:number;
  status:string;
  last_window_key:string;
  last_transition_at?:string;
  last_error:string;
  created_at:string;
  updated_at:string;
  next_start?:string;
  next_end?:string;
  timezone:string;
  history?:CalendarHistory[];
}
export interface CalendarHistory {id:number;task_id?:number;action:string;success:boolean;message:string;created_at:string}
export interface CalendarRunResult{task_id:number;ok:boolean;queued?:boolean;message:string}
export const calendarAPI={
 list:()=>http<{schedules:CalendarPlan[]}>("/schedules"),
 get:(id:number)=>http<CalendarPlan>(`/schedules/${id}`),
 save:(id:number|undefined,value:CalendarInput)=>http<CalendarPlan>(id?`/schedules/${id}`:"/schedules",{method:id?"PUT":"POST",body:JSON.stringify(value)}),
 enabled:(id:number,version:number,enabled:boolean)=>http<CalendarPlan>(`/schedules/${id}/enabled`,{method:"POST",body:JSON.stringify({version,enabled})}),
 remove:(id:number,version:number)=>http<{deleted:boolean}>(`/schedules/${id}?version=${version}`,{method:"DELETE"}),
 run:(id:number,version:number)=>http<{results:CalendarRunResult[]}>(`/schedules/${id}/run`,{method:"POST",body:JSON.stringify({version})}),
};
