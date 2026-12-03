import {useCallback, useEffect, useId, useRef, useState} from "react";
import {Minus, Plus} from "lucide-react";
import {useApi} from "../../api/ApiContext";
import type {BoardSettings} from "../../api/types";
import {ErrorState} from "../common/ErrorState";
import {useVisiblePolling} from "../../hooks/useVisiblePolling";
import {LoadingState} from "../common/LoadingState";
import {useToast} from "../toast/ToastContext";

export function AgentWorkSection() {
 const api=useApi(), toast=useToast(), id=useId();
 const loadHosts=useCallback(()=>api.registeredRunners(),[api]);
 const hosts=useVisiblePolling(loadHosts);
 const online=hosts.value?.hosts.filter(h=>h.online)??[];
 const capacity=online.reduce((sum,h)=>sum+(h.enabled?h.max_parallel:0),0);
 const stale=hosts.value!==null&&(hosts.error!==null||hosts.now-hosts.receivedAt>15000);
 const [settings,setSettings]=useState<BoardSettings|null>(null);
 const [error,setError]=useState<string|null>(null);
 const [busy,setBusy]=useState(false);
 const confirmed=useRef<BoardSettings|null>(null);
 const desired=useRef<Partial<BoardSettings>>({});
 const latest=useRef<BoardSettings|null>(null);
 const saving=useRef(false);
 const normalize=(s:BoardSettings):BoardSettings=>({...s,claude_workers:s.claude_workers??0,claude_worker_limit:s.claude_worker_limit??6,local_workers:s.local_workers??1,local_worker_limit:s.local_worker_limit??6,codex_weekly_limit:s.codex_weekly_limit??100,claude_weekly_limit:s.claude_weekly_limit??100});
 useEffect(()=>{let active=true; void api.settings().then(s=>{if(active){confirmed.current=normalize(s);latest.current=confirmed.current;setSettings(confirmed.current);}},e=>{if(active)setError(String(e));});return()=>{active=false;};},[api]);
 const change=async (patch:Partial<BoardSettings>)=>{
  if(!confirmed.current)return;
  desired.current={...desired.current,...patch};
  latest.current={...latest.current!,...patch};
  setSettings(latest.current);
  if(saving.current)return;
  saving.current=true;setBusy(true);
  try {
   while(Object.keys(desired.current).length){
    const target={...desired.current};desired.current={};
    confirmed.current=normalize(await api.editSettings(target));
    latest.current={...confirmed.current,...desired.current};
    setSettings(latest.current);
   }
  } catch(e) {
   desired.current={};
   try{confirmed.current=normalize(await api.settings());latest.current=confirmed.current;setSettings(confirmed.current);}catch{setSettings(null);setError("Settings are unconfirmed. Reload to see the current values.");}
   toast.error(`Couldn't save settings: ${String(e)}`);
  } finally {saving.current=false;setBusy(false);}
 };
 const adjust=(provider:"codex"|"claude"|"local",value:number)=>{
  if(!settings||!Number.isInteger(value))return;
  const field=`${provider}_workers` as const;
  const maximum=settings[`${provider}_worker_limit`];
  const count=Math.max(0,Math.min(maximum,value));
  // Expand capacity when needed; reducing one pool never constrains the others.
  const current=(f:"codex_workers"|"claude_workers"|"local_workers")=>latest.current?.[f]??settings[f];
  const others=(["codex_workers","claude_workers","local_workers"] as const).filter(f=>f!==field).reduce((sum,f)=>sum+current(f),0);
  const patch:Partial<BoardSettings>={[field]:count};
  if(count+others>(latest.current?.autonomous_in_flight_cap??settings.autonomous_in_flight_cap))patch.autonomous_in_flight_cap=Math.min(10,count+others);
  void change(patch);
 };
 // In-progress limit: how many autonomous tickets may be in design or build at once.
 const setInFlightCap=(value:number)=>{
  if(!settings||!Number.isInteger(value))return;
  void change({autonomous_in_flight_cap:Math.max(1,Math.min(10,value))});
 };
 return <section className="settings-section" aria-labelledby={`${id}-title`}>
  <h2 id={`${id}-title`} className="settings-section__title">Agent work</h2>
  <div className="field">
   <a href="#/settings?section=build-hosts">Build hosts</a>
   {hosts.value===null&&!hosts.error&&<LoadingState label="Loading build hosts"/>}
   {hosts.error&&<ErrorState message={hosts.error} onRetry={hosts.refresh}/>}
   {hosts.value&&<p className="muted small" role="status">{hosts.value.hosts.length===0?"No approved build hosts":`${online.length} ${online.length===1?"host":"hosts"} online · ${capacity} ${capacity===1?"build":"builds"} at once`}{stale?" · Status reading is stale":""}</p>}
  </div>
  {settings&&hosts.value?.hosts.length===0&&<div className="field">
   {/* Before any Windows build host is approved, the pre-build-host switch still
       turns Windows builds on and off. */}
   <label className="switch"><input type="checkbox" role="switch" className="switch__input" checked={settings.windows_runner_enabled} disabled={busy} onChange={e=>void change({windows_runner_enabled:e.target.checked})}/><span className="switch__track" aria-hidden="true"/><span className="switch__label">Windows builds (legacy runner)</span></label>
   <p className="muted small">The Windows PC set up before build hosts. Off stops agents starting builds that wait on Windows; queued work holds until it is back on. Once a Windows build host is approved, control moves to Build hosts.</p>
  </div>}
  {error&&<ErrorState message={error} onRetry={()=>window.location.reload()}/>}
  {settings&&<div className="field">
   {(["codex","claude"] as const).map(provider=>{
    const label=provider==="codex"?"Codex":"Claude";
    const field=`${provider}_workers` as const, cap=`${provider}_weekly_limit` as const;
    return <div className="account-work" key={provider}>
     <div><label className="field__label" htmlFor={`${id}-${provider}-workers`}>{label} runners</label>
      <div className="worker-stepper">
       <button type="button" className="button button--secondary" aria-label={`Fewer ${label} workers`} disabled={settings[field]===0} onClick={()=>adjust(provider,(latest.current?.[field]??settings[field])-1)}><Minus size={18}/></button>
       <input id={`${id}-${provider}-workers`} className="input" type="number" min={0} max={settings[`${provider}_worker_limit`]} step={1} value={settings[field]} onChange={e=>{if(e.target.value!=="")adjust(provider,Number(e.target.value));}}/>
       <button type="button" className="button button--secondary" aria-label={`More ${label} workers`} disabled={settings[field]>=settings[`${provider}_worker_limit`]} onClick={()=>adjust(provider,(latest.current?.[field]??settings[field])+1)}><Plus size={18}/></button>
       <span className="muted small" role="status">{settings[field]===0?"Paused":`Up to ${settings[field]} working`}   max {settings[`${provider}_worker_limit`]}</span>
      </div>
     </div>
     <div className="account-work__cap"><label className="field__label" htmlFor={`${id}-${provider}-cap`}>Weekly usage ceiling <strong>{settings[cap]}%</strong></label>
      <input id={`${id}-${provider}-cap`} aria-label={`${label} weekly usage ceiling`} type="range" min={0} max={100} step={1} value={settings[cap]} onChange={e=>void change({[cap]:Number(e.target.value)})}/>
      <p className="muted small">Pause new calls at this percentage used. Resumes below the ceiling after the weekly reset, or when you raise it.</p>
     </div>
    </div>;
   })}
   <div className="account-work">
    {/* The local pool runs on the board's own hardware, so it has no weekly usage ceiling. */}
    <div><label className="field__label" htmlFor={`${id}-local-workers`}>Local (Qwen) workers</label>
     <div className="worker-stepper">
      <button type="button" className="button button--secondary" aria-label="Fewer local workers" disabled={settings.local_workers===0} onClick={()=>adjust("local",(latest.current?.local_workers??settings.local_workers)-1)}><Minus size={18}/></button>
      <input id={`${id}-local-workers`} className="input" type="number" min={0} max={settings.local_worker_limit} step={1} value={settings.local_workers} onChange={e=>{if(e.target.value!=="")adjust("local",Number(e.target.value));}}/>
      <button type="button" className="button button--secondary" aria-label="More local workers" disabled={settings.local_workers>=settings.local_worker_limit} onClick={()=>adjust("local",(latest.current?.local_workers??settings.local_workers)+1)}><Plus size={18}/></button>
      <span className="muted small" role="status">{settings.local_workers===0?"Paused":`Up to ${settings.local_workers} working`}   max {settings.local_worker_limit}</span>
     </div>
     <p className="muted small">Runs on the house model over vLLM, at no subscription cost, and only takes small-tier tickets. 0 stands every local worker down within a minute; another model always reviews its work.</p>
    </div>
   </div>
   <div className="account-work">
    <div><label className="field__label" htmlFor={`${id}-in-flight-cap`}>In-progress limit per repo</label>
     <div className="worker-stepper">
      <button type="button" className="button button--secondary" aria-label="Lower the in-progress limit" disabled={busy||settings.autonomous_in_flight_cap<=1} onClick={()=>setInFlightCap((latest.current?.autonomous_in_flight_cap??settings.autonomous_in_flight_cap)-1)}><Minus size={18}/></button>
      <input id={`${id}-in-flight-cap`} className="input" type="number" min={1} max={10} step={1} value={settings.autonomous_in_flight_cap} onChange={e=>{if(e.target.value!=="")setInFlightCap(Number(e.target.value));}}/>
      <button type="button" className="button button--secondary" aria-label="Raise the in-progress limit" disabled={busy||settings.autonomous_in_flight_cap>=10} onClick={()=>setInFlightCap((latest.current?.autonomous_in_flight_cap??settings.autonomous_in_flight_cap)+1)}><Plus size={18}/></button>
      <span className="muted small" role="status">{`Up to ${settings.autonomous_in_flight_cap} autonomous ${settings.autonomous_in_flight_cap===1?"ticket":"tickets"} per repo in design or build`}</span>
     </div>
     <p className="muted small">A repo&apos;s new tickets wait in Ready while it has this many in design or build; other repos keep starting theirs, and workers go to the repo with the fewest tickets in hand. Bugs and tickets already started are not held back.</p>
    </div>
   </div>
   <p className="muted small">Each account shares one login across its runners. Current calls finish when paused, so concurrent work can pass the ceiling slightly. Unknown or stale usage allows work, as requested. Up to 10 autonomous stories per repo can be in flight across both accounts. Usage checks use scripts, not model tokens. {busy?"Saving ":""}</p>
  </div>}
 </section>;
}
