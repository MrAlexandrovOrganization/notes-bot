package webapp

const mapHead = `<!doctype html><html lang="ru"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Фото на карте · Notes</title>`
const mapLogin = mapHead + `<body style="background:#edf1ee;color:#123b36;font:16px system-ui;margin:12vh auto;padding:24px;max-width:340px"><form method="post" action="/mobile/v1/photo-map/login" style="border-radius:24px;padding:24px;background:white"><small>NOTES &nbsp; / &nbsp; ГАЛЕРЕЯ</small><h1>Фото на карте</h1><label>Пароль Notes<input style="display:block;width:100%;box-sizing:border-box;padding:12px;border-radius:10px;border:1px solid #aaa;margin:10px 0" type="password" name="password" autocomplete="current-password" required></label><button style="width:100%;padding:12px;border:none;border-radius:10px;background:#156956;color:white">Войти</button></form>`
const mapLoginError = mapLogin + `<p role="alert">Проверьте пароль и попробуйте ещё раз.</p>`
const mapHTML = mapHead + `
<link rel="stylesheet" href="/mobile/v1/photo-map/view.css">
<header><div><small>NOTES &nbsp; / &nbsp; ГАЛЕРЕЯ</small><h1>Фото на карте</h1></div>
<form method="post" action="/mobile/v1/photo-map/logout"><button>Выйти</button></form></header>
<section class="filters">
<label>С даты<input type="date" id="start"></label><label>По дату<input type="date" id="end"></label>
<label>Человек<select id="who"><option value="">Все люди</option></select></label>
<label>Место<select id="where"><option value="">Все места</option></select></label>
<label>Источник<select id="layer"><option value="">Все фото</option><option value="gps">GPS оригинала</option>
<option value="zone">Привязка к зоне</option><option value="text">Подпись без зоны</option>
<option value="empty">Без решения</option><option value="unknown">Не знаю</option>
<option value="none">Нет места</option><option value="inapplicable">Неприменимо</option>
<option value="later">Отложено</option></select></label>
<button id="reset">Сбросить</button></section>
<p id="info" role="status">Загружаем данные…</p>
<main><article>
<div class="field"><canvas id="grid" aria-label="Географическая сетка"></canvas><div id="pins"></div>
<nav><button id="plus" aria-label="Приблизить">+</button><button id="minus" aria-label="Отдалить">−</button><button id="fit">Обзор</button></nav>
<div class="key"><b>●</b> GPS оригинала　<i>◎</i> Центр зоны　<strong>◉</strong> Группа</div></div>
<p class="muted">В выборке до 100 последних фото и до 60 фото по каждой из восьми меток мест. Старые снимки могут отсутствовать. Круг показывает текущие границы зоны. Место на фото не определяет положение камеры.</p>
<p id="source" class="muted"></p></article>
<aside><div class="row"><h2 id="heading">Фотографии</h2><button id="all" hidden>Все фото</button></div>
<div id="items"></div><button id="more" hidden>Показать ещё</button></aside></main>
<dialog id="detail"><button id="close">Закрыть</button><div id="content"></div></dialog>
<script src="/mobile/v1/photo-map/view.js"></script></html>`

const mapCSS = `
*{box-sizing:border-box}body{margin:auto;max-width:1550px;padding:28px 4vw;background:#f6f7f5;color:#173c36;font:15px/1.45 system-ui,sans-serif}
header,.row,.filters,.key,nav{display:flex;align-items:center;justify-content:space-between;gap:10px}
h1,h2,p{margin:0}h1{font-size:clamp(25px,3vw,40px);letter-spacing:-.045em}h2{font-size:19px;overflow-wrap:anywhere}
small,label{font-size:12px;color:#526960;font-weight:600}small{letter-spacing:.13em}
button,input,select{font:inherit;color:inherit;padding:9px 13px;border:1px solid #d5ded8;border-radius:11px;background:white;min-height:42px}
button{cursor:pointer}button:hover,button:focus-visible{background:#e2eeeb}
.filters{margin:22px 0 15px;align-items:end;flex-wrap:wrap}
label{flex:1;min-width:135px}label:nth-child(n+3){flex:1.45}input,select{display:block;width:100%;min-width:0;margin-top:5px;font-size:14px;font-weight:400;color:#183531}
main{display:grid;grid-template-columns: minmax(0,1.8fr) minmax(315px,1fr);margin:14px 0;gap:18px}
.field{position:relative;overflow:hidden;border-radius:20px;border:1px solid #ceded6;height:clamp(410px,63vh,830px);background:#e6efeb;isolation:isolate}
canvas,#pins{position:absolute;inset:0;width:100%;height:100%}canvas{touch-action:none;cursor:grab}#pins{pointer-events:none}
nav,.key{position:absolute;right:12px;top:12px;gap:4px}nav button{font-weight:bold;box-shadow:0 2px 6px #1233}
.key{top:auto;bottom:10px;left:10px;right:auto;background:#ffffffed;border-radius:10px;padding:5px 10px;font-size:12px;max-width:95%}
b{color:#b35118}i{color:#12654f}strong{color:#484796}
.pin{pointer-events:auto;position:absolute;transform:translate(-50%,-50%);background:#12654f;border:3px solid white;min-width:38px;min-height:38px;border-radius:40px;color:white;font-weight:650;box-shadow:0 3px 8px #18352d33;max-width:170px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.pin.gps{background:#b35118}.pin.group{background:#484796}.pin:hover,.pin:focus-visible{background:#102e27;z-index:2}
aside,dialog{background:white;border:1px solid #e1e7e1;border-radius:20px;padding:16px;max-height:76vh;overflow:auto;min-width:0}
.row{margin-bottom:13px}#items{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:10px}
.pic{text-align:left;overflow-wrap:anywhere;padding:0 0 9px;overflow:hidden;font-size:13px}
.pic span,.pic time{display:block;padding:5px 8px 0}.pic time,.muted{color:#536b63;font-size:13px}
img{display:block;width:100%;height:125px;object-fit:contain;background:#eef0eb}#more{margin-top:14px;width:100%}
article p{margin:10px 4px}dialog{color:inherit;width:min(92vw,540px);max-height:89vh}dialog::backdrop{background:#122c27a6}
dialog img{height:36vh;border-radius:12px}dialog p,dialog h2,dialog img{margin:12px 0;overflow-wrap:anywhere}a{color:#116451}#close{display:block;margin-left:auto}
@media(max-width:800px){body{padding:16px}main{display:block}.field{height:44vh;min-height:310px}aside{max-height:none}label,label:nth-child(n+3){flex:1 0 42%;min-width:0}input,select{font-size:16px;padding:7px}.key{font-size:10px}.filters{margin-top:10px}.pin{font-size:12px;max-width:144px}}
`
