// Overview of paired panels, at the top of the Multi-control settings.
(() => {
  const pane=$('#settings-pane-multi-control .multi-control-sections');
  if(!pane)return;
  let panels=[],share=true,loading=false,loaded=false,failure='';
  const section=document.createElement('details');section.className='setting-section';section.open=true;section.id='mc-overview';
  section.innerHTML=`<summary data-i18n="po.title"></summary><div class="setting-section-body"><p class="mc-note" data-i18n="po.note"></p><div id="mc-overview-grid" class="po-grid"></div>
    <div class="setting-row"><div><label for="mc-share-status" data-i18n="po.share"></label><p data-i18n="po.shareDesc"></p></div><div class="setting-control switch-control"><label class="switch"><input id="mc-share-status" type="checkbox"><span></span></label></div></div></div>`;
  pane.prepend(section);muiApply(section);
  const states={online:['online','mc.online'],hidden:['','po.hidden'],upgrade:['warn','po.upgrade'],offline:['bad','mc.offline']};
  const part=(used,total)=>total?Math.min(100,used/total*100):0;
  const key=id=>'mui-panel-url:'+id;
  function saved(id){try{return localStorage.getItem(key(id))||'';}catch{return '';}}
  function meter(label,value,detail){
    const level=value<80?'':value<90?' warn':' bad';
    return `<div class="po-meter${level}" title="${esc(detail)}"><span>${esc(label)}</span><i role="img" aria-label="${esc(label+' '+value.toFixed(0)+'%')}"><b style="width:${value.toFixed(1)}%"></b></i><bdi dir="ltr">${value.toFixed(0)}%</bdi></div>`;
  }
  function version(label,value,outdated){
    return `<span>${esc(label)} <bdi dir="ltr">${esc(value||'—')}</bdi>${outdated?` <span class="mc-status warn">${esc(muiT('po.outdated'))}</span>`:''}</span>`;
  }
  function facts(status){
    const rows=[
      ['po.speed',`${SF('arrow-up')}${fmtSpeed(status.speedUp)} ${SF('arrow-down')}${fmtSpeed(status.speedDown)}`],
      ['po.today',`${SF('arrow-up')}${fmt(status.todayUp)} ${SF('arrow-down')}${fmt(status.todayDown)}`],
      ['po.clients',esc(muiT('po.clientsValue',{online:status.clientsOnline,total:status.clients}))],
      ['po.uptime',esc(status.coreRunning?duration(status.coreUptime):'—')],
    ];
    return '<dl class="po-facts">'+rows.map(([label,value])=>`<div><dt>${muiT(label)}</dt><dd>${value}</dd></div>`).join('')+'</dl>';
  }
  function card(panel){
    const status=panel.status,stopped=status&&!status.coreRunning;
    const [tone,label]=stopped?['bad','po.coreStopped']:states[panel.state]||states.offline;
    const lastSeen=panel.state==='offline'&&panel.lastSeen&&!panel.lastSeen.startsWith('0001-')?muiT('po.lastSeen',{time:muiDateTime(panel.lastSeen)}):'';
    let body;
    if(status){
      const cpu=meter('CPU',Math.min(100,status.cpuPercent||0),muiT('dash.cpuCaption',{cores:status.cpuCores||0}));
      const memory=meter(muiT('po.memory'),part(status.memoryUsed,status.memoryTotal),fmt(status.memoryUsed)+' / '+fmt(status.memoryTotal));
      const disk=meter(muiT('po.disk'),part(status.diskUsed,status.diskTotal),fmt(status.diskUsed)+' / '+fmt(status.diskTotal));
      body=`<div class="po-versions">${version(muiT('po.panel'),panelVersionLabel(status.panelVersion),panel.panelOutdated)}${version('Mihomo',status.coreVersion,panel.coreOutdated)}</div><div class="po-meters">${cpu}${memory}${disk}</div>${facts(status)}`;
    }else body=`<p class="po-reason">${esc(panel.state==='hidden'?muiT('po.hiddenNote'):panel.error||'')}${lastSeen?`<small>${esc(lastSeen)}</small>`:''}</p>`;
    const edit=saved(panel.id)?`<button type="button" class="mihomo-icon" data-po-edit="${esc(panel.id)}" title="${muiT('po.editAddress')}" aria-label="${muiT('po.editAddress')}">${SF('edit')}</button>`:'';
    const actions=panel.self?'':`<footer><button type="button" class="outline-btn" data-po-open="${esc(panel.id)}">${SF('link')}<span>${muiT('po.open')}</span></button>${edit}</footer>`;
    return `<article class="po-card"><header><strong title="${esc(panel.endpoint)}">${esc(panel.name)}</strong>${panel.self?`<span class="mc-status">${esc(muiT('po.self'))}</span>`:''}<span class="mc-status ${tone}">${esc(muiT(label))}</span></header>${body}${actions}</article>`;
  }
  function render(){
    const grid=$('#mc-overview-grid');
    if(failure&&!panels.length)grid.innerHTML=`<div class="vpngate-status-error">${esc(failure)}</div>`;
    else grid.innerHTML=panels.map(card).join('')+(loaded&&panels.length<2?`<p class="mc-note">${esc(muiT('po.empty'))}</p>`:'');
    $('#mc-share-status').checked=share;
    $$('[data-po-open]',grid).forEach(button=>button.onclick=()=>openPanel(button.dataset.poOpen,false));
    $$('[data-po-edit]',grid).forEach(button=>button.onclick=()=>openPanel(button.dataset.poEdit,true));
  }
  // The other panel does not tell its path, so the address is asked for once and
  // stays in this browser.
  async function openPanel(id,edit){
    const panel=panels.find(item=>item.id===id);if(!panel)return;
    let address=saved(id);
    if(!address||edit){
      const input=await muiPrompt(muiT('po.askAddress',{name:panel.name}),address||(panel.endpoint?panel.endpoint+'/':'https://'),{title:muiT('po.open'),type:'url'});
      if(input===null||input===undefined||input===false)return;
      address=String(input).trim();
      try{
        if(address&&!['http:','https:'].includes(new URL(address).protocol))throw new Error('scheme');
        if(address)localStorage.setItem(key(id),address);else localStorage.removeItem(key(id));
      }catch{toast(muiT('po.badAddress'),true);return;}
      render();
      if(edit||!address)return;
    }
    window.open(address,'_blank','noopener,noreferrer');
  }
  const visible=()=>app.currentView==='settings'&&$('#settings-pane-multi-control').classList.contains('active')&&!document.hidden;
  async function load(){
    if(loading||!visible())return;
    loading=true;
    try{
      const result=await api('/api/multi-control/overview');
      panels=result.panels||[];share=result.shareStatus;failure='';loaded=true;
    }catch(error){failure=error.message;}
    finally{loading=false;}
    render();
  }
  $('#mc-share-status').onchange=async event=>{
    const field=event.target;
    share=field.checked;field.disabled=true;
    try{await api('/api/multi-control/share-status',{method:'PUT',body:JSON.stringify({shareStatus:share})});toast(muiT(share?'po.shareOn':'po.shareOff'));}
    catch(error){share=!share;toast(error.message,true);}
    finally{field.disabled=false;field.checked=share;}
  };
  $('[data-settings-tab="multi-control"]').addEventListener('click',()=>setTimeout(load));
  window.addEventListener('mui-langchange',render);
  const timer=setInterval(load,5000);
  window.addEventListener('pagehide',()=>clearInterval(timer));
})();
