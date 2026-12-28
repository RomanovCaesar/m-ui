// Rule sets (Mihomo's rule-providers): lists of domains or addresses for RULE-SET
// rules. mihomo-settings.js owns the draft and passes itself in as `host`.
window.muiRuleSets=host=>{
  const base='https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/';
  const presets=[
    ['geosite','category-ads-all'],['geosite','category-ai-!cn'],['geosite','openai'],['geosite','anthropic'],['geosite','youtube'],['geosite','netflix'],['geosite','disney'],
    ['geosite','spotify'],['geosite','tiktok'],['geosite','telegram'],['geosite','github'],['geosite','google'],['geosite','microsoft'],['geosite','apple'],['geosite','steam'],
    ['geosite','speedtest'],['geosite','cn'],['geosite','geolocation-!cn'],['geosite','private'],['geoip','telegram'],['geoip','cn'],['geoip','private'],
  ];
  const errors=new Map(),busy=new Set();
  let statuses=[],fetching=false,fetchedAt=0,editing='';
  const draft=()=>host.draft(),sets=()=>draft().ruleSets;
  const logical=['AND','OR','NOT'];
  const quoted=name=>name.replace(/[.*+?^${}()|[\]\\]/g,'\\$&');
  const inLogical=name=>new RegExp('(\\(\\s*RULE-SET\\s*,\\s*)'+quoted(name)+'(?=\\s*[,)])','gi');
  const uses=(rule,name)=>rule.type==='RULE-SET'?rule.payload===name:logical.includes(rule.type)&&inLogical(name).test(rule.payload||'');
  function pending(item){
    const saved=(app.state?.state?.ruleSets||[]).find(candidate=>candidate.id===item.id);
    return !saved||JSON.stringify(saved)!==JSON.stringify(item);
  }
  async function refresh(force=false){
    if(fetching||app.currentView!=='mihomo'||!(app.state?.state?.ruleSets||[]).length||(!force&&Date.now()-fetchedAt<3000))return;
    fetching=true;fetchedAt=Date.now();
    try{statuses=await api('/api/mihomo/rule-sets')||[];}catch{statuses=[];}
    finally{fetching=false;}
    render();
  }
  function rulesHTML(item,status){
    if(pending(item))return `<span class="mihomo-pill">${esc(muiT('mh.vpngatePending'))}</span>`;
    if(!status?.loaded)return `<span class="mihomo-pill" title="${esc(muiT('pp.notLoadedNote'))}">${esc(muiT('pp.notLoaded'))}</span>`;
    if(!status.updatedAt)return `<span class="mihomo-pill fallback" title="${esc(muiT('rs.waitingNote'))}">${esc(muiT('rs.waiting'))}</span>`;
    return `<span class="mihomo-pill ${status.rules?'group':'fallback'}">${esc(muiT('rs.rules',{total:status.rules}))}</span>`;
  }
  function render(){
    const box=$('#mihomo-ruleset-table');
    if(!box||!host.visible())return;
    if(!sets().length){box.innerHTML='';return;}
    box.innerHTML=`<h3 class="mihomo-subhead">${muiT('rs.title')}</h3><div class="mihomo-table-wrap"><table class="mihomo-table m-cards"><thead><tr><th>#</th><th>${muiT('mh.colName')}</th><th>${muiT('rs.type')}</th><th>${muiT('pp.colSource')}</th><th>${muiT('rs.colRules')}</th><th>${muiT('pp.colUpdated')}</th><th>${muiT('mh.colActions')}</th></tr></thead><tbody>${sets().map((item,index)=>{
      const status=pending(item)?null:statuses.find(entry=>entry.name===item.name),error=pending(item)?'':errors.get(item.name),updated=status?.updatedAt?muiDateTime(status.updatedAt):'';
      let link='—';try{link=new URL(item.url).host;}catch{}
      return `<tr><td>${index+1}</td><td class="mihomo-name">${esc(item.name)}</td><td data-label="${muiT('rs.type')}"><div>${esc(muiT('rs.'+item.behavior))} <span class="mihomo-pill">${esc(item.format)}</span></div></td><td data-label="${muiT('pp.colSource')}"><bdi dir="ltr">${esc(link)}</bdi></td><td data-label="${muiT('rs.colRules')}"><div>${rulesHTML(item,status)}${error?`<div class="vpngate-status-error">${esc(error)}</div>`:''}</div></td><td data-label="${muiT('pp.colUpdated')}"${updated?'':' data-empty'}><bdi dir="ltr">${esc(updated||'—')}</bdi></td><td><div class="mihomo-actions"><button type="button" class="mihomo-icon" data-set-update="${esc(item.name)}" title="${muiT('pp.updateNow')}" ${status?.loaded&&!busy.has(item.name)?'':'disabled'}>${SF('sync')}</button><button type="button" class="mihomo-icon" data-set-edit="${esc(item.id)}" title="${muiT('action.edit')}">${SF('edit')}</button><button type="button" class="mihomo-icon danger" data-set-delete="${esc(item.id)}" title="${muiT('action.delete')}">${SF('delete')}</button></div></td></tr>`;
    }).join('')}</tbody></table></div>`;
    $$('[data-set-update]',box).forEach(button=>button.onclick=()=>update(button.dataset.setUpdate));
    $$('[data-set-edit]',box).forEach(button=>button.onclick=()=>open(button.dataset.setEdit));
    $$('[data-set-delete]',box).forEach(button=>button.onclick=()=>remove(button.dataset.setDelete));
  }
  async function update(name){
    busy.add(name);errors.delete(name);render();
    try{
      statuses=await api('/api/mihomo/rule-sets',{method:'POST',body:JSON.stringify({name})})||[];fetchedAt=Date.now();
      toast(muiT('rs.updated',{name,total:statuses.find(item=>item.name===name)?.rules||0}));
    }catch(error){errors.set(name,error.message);toast(error.message,true);}
    finally{busy.delete(name);render();}
  }
  async function remove(id){
    const item=sets().find(candidate=>candidate.id===id);if(!item)return;
    if(draft().routingRules.some(rule=>uses(rule,item.name))){toast(muiT('mh.cannotDelete',{deps:muiT('mh.depRule',{type:'RULE-SET'}),name:item.name}),true);return;}
    if(!await muiConfirm(muiT('rs.confirmDelete',{name:item.name}),{danger:true}))return;
    draft().ruleSets=sets().filter(candidate=>candidate.id!==id);host.markDirty();
  }
  function ensureModal(){
    if($('#mihomo-ruleset-modal'))return;
    const modal=document.createElement('div');modal.className='modal-backdrop';modal.id='mihomo-ruleset-modal';
    modal.innerHTML=`<section class="modal-panel mihomo-modal" role="dialog" aria-modal="true" aria-labelledby="mihomo-ruleset-title"><header class="modal-titlebar"><span id="mihomo-ruleset-title"></span><button type="button" class="modal-close" data-set-close>${SF('close')}</button></header><form id="mihomo-ruleset-form" autocomplete="off"><div class="modal-content"><div class="mihomo-form-note" data-i18n="rs.note"></div><div class="mihomo-form-grid">
      <label class="mihomo-field full" data-set-new><span data-i18n="rs.preset"></span><select name="preset"><option value="" data-i18n="rs.presetNone"></option>${presets.map(([kind,name])=>`<option value="${kind}/${name}">${kind}: ${name}</option>`).join('')}</select><small data-i18n="rs.presetNote"></small></label>
      <label class="mihomo-field"><span data-i18n="mh.colName"></span><input name="name" maxlength="128" required></label><label class="mihomo-field"><span data-i18n="pp.interval"></span><input name="updateHours" type="number" min="1" max="720" step="1" required></label>
      <label class="mihomo-field full"><span data-i18n="rs.url"></span><input name="url" type="url" dir="ltr" inputmode="url" required spellcheck="false" placeholder="https://"></label>
      <label class="mihomo-field"><span data-i18n="rs.type"></span><select name="behavior"><option value="domain" data-i18n="rs.domain"></option><option value="ipcidr" data-i18n="rs.ipcidr"></option><option value="classical" data-i18n="rs.classical"></option></select><small data-i18n="rs.typeNote"></small></label><label class="mihomo-field"><span data-i18n="rs.format"></span><select name="format"><option value="yaml">yaml</option><option value="text">text</option><option value="mrs">mrs</option></select></label>
      <label class="mihomo-field full"><span data-i18n="pp.proxy"></span><select name="proxy"></select><small data-i18n="rs.proxyNote"></small></label>
      <div class="mihomo-field full" data-set-new><label class="mihomo-check"><input name="createRule" type="checkbox"><span data-i18n="rs.createRule"></span></label></div>
      <label class="mihomo-field full" data-set-new data-set-rule><span data-i18n="mh.colOutbound"></span><select name="target"></select></label>
      </div><div class="mihomo-form-error" id="mihomo-ruleset-error" role="alert" hidden></div></div><footer class="modal-footer"><button type="button" class="outline-btn" data-set-close data-i18n="common.cancel"></button><button type="submit" class="primary-btn" data-i18n="mh.applyToDraft"></button></footer></form></section>`;
    document.body.appendChild(modal);muiApply(modal);
    const form=$('#mihomo-ruleset-form'),fields=form.elements;
    $$('[data-set-close]',modal).forEach(button=>button.onclick=()=>closeModal(modal));
    modal.onclick=event=>{if(event.target===modal)closeModal(modal);};
    form.onsubmit=save;
    fields.createRule.onchange=syncForm;fields.behavior.onchange=syncForm;
    fields.preset.onchange=()=>{
      const [kind,name]=fields.preset.value.split('/');if(!name)return;
      fields.name.value=kind+'-'+name;fields.url.value=base+kind+'/'+name+'.mrs';
      fields.behavior.value=kind==='geoip'?'ipcidr':'domain';syncForm();fields.format.value='mrs';
      fields.target.value=name==='category-ads-all'?'REJECT':'DIRECT';
    };
    fields.url.onchange=()=>{
      const extension=/\.(mrs|ya?ml|txt|list)(?:[?#]|$)/i.exec(fields.url.value)?.[1]?.toLowerCase();if(!extension)return;
      const format=extension==='mrs'?'mrs':extension.startsWith('y')?'yaml':'text';
      if(format!=='mrs'||fields.behavior.value!=='classical')fields.format.value=format;
    };
  }
  function syncForm(){
    const form=$('#mihomo-ruleset-form'),fields=form.elements,classical=fields.behavior.value==='classical';
    const mrs=fields.format.querySelector('[value="mrs"]');mrs.disabled=classical;
    if(classical&&fields.format.value==='mrs')fields.format.value='yaml';
    $$('[data-set-new]',form).forEach(field=>field.hidden=!!editing||(field.hasAttribute('data-set-rule')&&!fields.createRule.checked));
  }
  function open(id=''){
    ensureModal();editing=id;
    const form=$('#mihomo-ruleset-form'),fields=form.elements,item=sets().find(candidate=>candidate.id===id)||{behavior:'domain',format:'mrs',updateHours:24,proxy:'DIRECT'};
    form.reset();showError('');
    fields.proxy.innerHTML=['DIRECT',...draft().outbounds.map(outbound=>outbound.name)].map(name=>`<option value="${esc(name)}">${esc(name)}</option>`).join('');
    fields.target.innerHTML=host.targetOptions('DIRECT');
    for(const name of ['name','url','behavior','format','updateHours'])fields[name].value=item[name]??'';
    fields.proxy.value=item.proxy||'DIRECT';fields.createRule.checked=!id;
    syncForm();retitle();openModal('mihomo-ruleset-modal');(id?fields.name:fields.preset).focus();
  }
  function retitle(){if($('#mihomo-ruleset-modal'))$('#mihomo-ruleset-title').textContent=muiT(editing?'rs.edit':'rs.add');}
  function showError(message){const box=$('#mihomo-ruleset-error');box.textContent=message;box.hidden=!message;if(message)box.scrollIntoView({block:'nearest'});}
  function save(event){
    event.preventDefault();
    const fields=event.currentTarget.elements,previous=sets().find(item=>item.id===editing);
    // The key order follows the server's, so an unchanged set is not shown as pending.
    const item={id:previous?.id||host.freshID('set'),name:fields.name.value.trim(),url:fields.url.value.trim(),behavior:fields.behavior.value,format:fields.format.value,updateHours:Number(fields.updateHours.value),proxy:fields.proxy.value};
    if(/[,()\/]/.test(item.name)||!item.name){showError(muiT('rs.badName'));return;}
    if(sets().some(entry=>entry!==previous&&entry.name===item.name)){showError(muiT('rs.nameTaken',{name:item.name}));return;}
    if(previous){
      sets()[sets().indexOf(previous)]=item;
      if(previous.name!==item.name)for(const rule of draft().routingRules){
        if(rule.type==='RULE-SET'){if(rule.payload===previous.name)rule.payload=item.name;}
        else if(logical.includes(rule.type))rule.payload=rule.payload.replace(inLogical(previous.name),(_,start)=>start+item.name);
      }
    }else{
      sets().push(item);
      if(fields.createRule.checked)host.addRule({id:host.freshID('rule'),type:'RULE-SET',payload:item.name,target:fields.target.value,noResolve:false});
    }
    closeModal($('#mihomo-ruleset-modal'));host.markDirty();
  }
  // The panel downloads these while it saves, which takes a moment.
  const downloading=()=>sets().some(item=>{
    const saved=(app.state?.state?.ruleSets||[]).find(entry=>entry.id===item.id);
    return item.proxy==='DIRECT'&&(!saved||saved.url!==item.url||saved.behavior!==item.behavior||saved.format!==item.format);
  });
  return {render,refresh,open,retitle,downloading};
};
