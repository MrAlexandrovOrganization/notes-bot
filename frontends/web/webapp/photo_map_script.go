package webapp

const mapJS = `'use strict';
const base='/mobile/v1/photo-map', $=id=>document.getElementById(id);
const grid=$('grid'),ctx=grid.getContext('2d'),dialog=$('detail');
const fields=['start','end','who','where','layer'];
let db,zones,rows=[],pins=[],shown=[],limit=12,lat=0,lon=0,scale=100,w,h,drag;
const el=(tag,text)=>{const n=document.createElement(tag);if(text)n.textContent=text;return n};
const key=x=>x.id||'text:'+x.name;
const state={empty:'Без решения',unknown:'Не знаю',none:'Нет места',inapplicable:'Неприменимо',later:'Отложено',selected:'Место выбрано'};
const display=p=>(p.places||[]).map(x=>x.name).join(' · ')||state[p.state]||'Нет данных';
function thumb(p){
 const img=el('img');img.alt='Миниатюра';img.loading='lazy';img.src=base+'/thumb?id='+p.id;
 img.onerror=()=>{img.alt='Миниатюра недоступна'};return img
}
async function request(path){
 const r=await fetch(base+path,{cache:'no-store',redirect:'error'});
 if(r.status===401){location.reload();throw Error()}
 if(!r.ok)throw Error();
 return r.json()
}
function populate(id,labels){
 const unique=new Map(labels.map(x=>[key(x),x]));
 const counts=new Map();
 for(const x of unique.values())counts.set(x.name,(counts.get(x.name)||0)+1);
 for(const [k,x] of [...unique].sort((a,b)=>a[1].name.localeCompare(b[1].name,'ru'))){
 $(id).add(new Option(x.name+(x.id?(counts.get(x.name)>1?' · '+x.id.slice(0,6):''):' · подпись'),k))
 }
}
const hasZone=p=>(p.places||[]).some(x=>zones.has(x.id));
function filter(){
 if(!db)return;
 const [start,end,who,where,layer]=fields.map(f=>$(f).value);
 rows=db.photos.filter(p=>
 (!start||p.date&&p.date>=start)&&(!end||p.date&&p.date<=end)&&
 (!who||p.people?.some(x=>key(x)===who))&&(!where||p.places?.some(x=>key(x)===where))&&
 (!layer||layer===p.state||layer==='gps'&&p.exif||layer==='zone'&&hasZone(p)||layer==='text'&&p.places?.some(x=>!zones.has(x.id))));
 const groups=new Map(),onMap=new Set();
 function add(k,point,p){
 if(!groups.has(k))groups.set(k,{...point,ids:new Set()});
 groups.get(k).ids.add(p.id);onMap.add(p.id)
 }
 for(const p of rows){
 if(p.exif&&(!layer||layer==='gps'))add('gps'+p.id,{name:'GPS',gps:true,lat:p.exif.latitude,lon:p.exif.longitude},p);
 if(!layer||layer==='zone')for(const x of p.places||[]){
 if(zones.has(x.id)&&(!where||where===x.id))add(x.id,zones.get(x.id),p)
 }
 }
 pins=[...groups.values()];
 $('info').textContent='В выборке: '+rows.length+'   ·   На карте: '+onMap.size+'   ·   Вне карты: '+(rows.length-onMap.size);
 rows.sort((a,b)=>Number(onMap.has(b.id))-Number(onMap.has(a.id)));
 select();fit()
}
function select(group){
 shown=group?rows.filter(p=>group.ids.has(p.id)):rows;
 $('heading').textContent=(group?group.names.join(' · '):'Фотографии')+' ('+shown.length+')';
 $('all').hidden=!group;
 limit=12;render()
}
function render(){
 const old=new Map([...$('items').children].map(n=>[n.dataset.id,n]));
 const items=$('items');items.replaceChildren();
 if(!shown.length)items.append(el('p','Нет снимков по этим фильтрам.'));
 for(const p of shown.slice(0,limit)){
 if(old.has(p.id)){items.append(old.get(p.id));continue}
 const btn=el('button');btn.className='pic';btn.dataset.id=p.id;
 btn.append(thumb(p),el('time',p.date||'Без даты'),el('span',(p.exif?'GPS · ':'')+display(p)));
 btn.onclick=()=>{location.hash=p.id};items.append(btn)
 }
 $('more').hidden=shown.length<=limit
}
async function openPhoto(){
 const p=db?.photos.find(p=>p.id===location.hash.slice(1));
 if(!p){dialog.close();return}
 const box=$('content');box.replaceChildren(thumb(p),el('h2',display(p)));
 box.append(el('p',(p.date||'Без даты')+(p.date_source==='filename'?' · дата из имени файла':'')));
 if(p.people)box.append(el('p','Люди: '+p.people.map(x=>x.name).join(', ')));
 for(const x of p.places||[])box.append(el('p',x.name+(zones.has(x.id)?' · привязка к месту, центр зоны':' · нет связи с активной зоной')));
 if(p.exif){
 const e=p.exif;box.append(el('p','GPS оригинала · '+e.latitude.toFixed(5)+', '+e.longitude.toFixed(5)+(e.accuracy_m?' · ±'+Math.ceil(e.accuracy_m)+' м':' · точность неизвестна')+(e.gps_at?' · '+e.gps_at:'')))
 }
 if(!dialog.open)dialog.showModal();
 if(p.day){
 const link=el('a','Открыть день '+p.day+' в Notes');link.href='/day?date='+encodeURIComponent(p.day);link.target='_blank';link.rel='noopener noreferrer';
 const note=el('p','Проверяем отметки дня…');box.append(link,note);
 try{
 const names=await request('/day?date='+encodeURIComponent(p.day));
 note.textContent=names.length?'Только в дневнике за этот день: '+names.join(', ')+'. Эти отметки не задают место съёмки.':'В дневнике за этот день нет отметок места.'
 }catch{note.textContent='Отметки дня недоступны.'}
 }
}
// Local equirectangular view, centered on the selected measurements.
// Longitudes wrap around the first point, including at the date line.
const wrap=d=>((d+540)%360+360)%360-180;
let cos=1;
function fit(){
 const origin=pins[0]?.lon||0;
 const xs=pins.map(p=>wrap(p.lon-origin)),ys=pins.map(p=>p.lat);
 const minX=pins.length?Math.min(...xs):0,maxX=pins.length?Math.max(...xs):0;
 const minY=pins.length?Math.min(...ys):0,maxY=pins.length?Math.max(...ys):0;
 lon=wrap(origin+(minX+maxX)/2);lat=(minY+maxY)/2;
 cos=Math.max(.02,Math.cos(lat*Math.PI/180));
 const padding=Math.max(.003,...pins.map(p=>(p.radius||0)/90000));
 scale=pins.length?Math.max(.5,Math.min((grid.clientWidth-100)/((maxX-minX)*cos+padding*2),(grid.clientHeight-130)/(maxY-minY+padding*2))):2;
 draw()
}
function draw(){
 w=grid.clientWidth;h=grid.clientHeight;
 const d=Math.min(devicePixelRatio,2);
 grid.width=w*d;grid.height=h*d;ctx.scale(d,d);
 ctx.strokeStyle='#c8dbd4';ctx.fillStyle='#54746b';ctx.font='11px system-ui';
 for(const vertical of [true,false]){
 const step=scale*(vertical?cos:1),center=vertical?lon:lat,length=vertical?w:h;
 const gap=Math.pow(2,Math.ceil(Math.log2(100/step)));
 for(let v=Math.ceil((center-length/2/step)/gap)*gap;v<=center+length/2/step;v+=gap){
 const at=length/2+(v-center)*step*(vertical?1:-1);
 if(!vertical&&Math.abs(v)>90)continue;
 ctx.beginPath();ctx.moveTo(vertical?at:0,vertical?0:at);ctx.lineTo(vertical?at:w,vertical?h:at);ctx.stroke();
 ctx.fillText((vertical?wrap(v):v).toFixed(Math.max(0,Math.ceil(-Math.log10(gap))+1))+'°',vertical?at+4:6,vertical?16:at-6)
 }
 }
 const clusters=[];
 for(const point of pins){
 const x=w/2+wrap(point.lon-lon)*cos*scale,y=h/2+(lat-point.lat)*scale;
 if(point.radius){
 ctx.beginPath();ctx.arc(x,y,Math.min(1e6,point.radius*scale/111320),0,2*Math.PI);
 ctx.fillStyle='#1780661a';ctx.strokeStyle='#39887699';ctx.fill();ctx.stroke()
 }
 if(x<0||x>w||y<0||y>h)continue;
 let group=clusters.find(g=>Math.abs(g.x-x)<112&&Math.abs(g.y-y)<48);
 if(!group){group={x,y,names:[],ids:new Set(),gps:point.gps,count:0};clusters.push(group)}
 group.count++;
 if(!group.names.includes(point.name))group.names.push(point.name);
 point.ids.forEach(id=>group.ids.add(id))
 }
 $('pins').replaceChildren();
 for(const g of clusters){
 const btn=el('button',(g.count>1?'Группа':g.names[0])+' · '+g.ids.size);
 btn.className='pin '+(g.count>1?'group':g.gps?'gps':'zone');btn.title=g.names.join(' · ');
 btn.style.left=g.x+'px';btn.style.top=g.y+'px';
 btn.onclick=()=>{select(g);if(innerWidth<801)$('heading').scrollIntoView({block:'center'})};
 $('pins').append(btn)
 }
}
function zoom(f){scale=Math.max(.5,Math.min(250000,scale*f));draw()}
$('plus').onclick=()=>zoom(2);$('minus').onclick=()=>zoom(.5);$('fit').onclick=fit;
grid.onpointerdown=e=>{drag=[e.clientX,e.clientY,lon,lat];grid.setPointerCapture(e.pointerId)};
grid.onpointermove=e=>{if(drag){lon=wrap(drag[2]-(e.clientX-drag[0])/scale/cos);lat=Math.max(-90,Math.min(90,drag[3]+(e.clientY-drag[1])/scale));draw()}};
grid.onlostpointercapture=()=>{drag=null};
window.onresize=draw;
$('all').onclick=()=>select();$('more').onclick=()=>{limit+=12;render()};
$('close').onclick=()=>dialog.close();dialog.onclose=()=>history.replaceState(null,'',base);
window.onhashchange=openPhoto;
fields.forEach(f=>$(f).onchange=filter);
$('reset').onclick=()=>{fields.forEach(f=>$(f).value='');filter()};
window.addEventListener('pageshow',e=>{if(e.persisted)location.reload()});
async function checkSession(){
 if(document.hidden||!db)return;
 try{
 const r=await fetch(base+'/data',{method:'HEAD',cache:'no-store',redirect:'error'});
 if(!r.ok||r.headers.get('X-Map-Version')!==db.updated)location.reload()
 }catch{location.reload()}
}
document.addEventListener('visibilitychange',checkSession);
setInterval(checkSession,60000);
async function load(){
 try{
 db=await request('/data');zones=new Map(db.zones.map(z=>[z.id,z]));
 populate('who',db.photos.flatMap(p=>p.people||[]));populate('where',db.photos.flatMap(p=>p.places||[]));
 $('source').textContent='Обновлено '+new Date(db.updated).toLocaleString('ru')+'. '+(db.checked===null?'Чтение GPS оригиналов ещё не подключено.':'Проверено новых оригиналов: '+db.checked+'.')+' Предположения по маршруту отключены.';
 filter();openPhoto()
 }catch{
 $('info').textContent='Снимок данных пока недоступен. Повторим через 30 секунд.';setTimeout(load,30000)
 }
}
load();`
