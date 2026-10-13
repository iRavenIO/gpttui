package engine

import (
	"encoding/json"
	"strconv"
	"strings"
)

// hookJS tees the body of every fetch whose path matches answerPath and
// hands it to Go through the __gptEmit binding. Each stream gets a number
// (i); start reports the URL, method and HTTP status. end is always sent,
// also when the stream is aborted (Stop) or breaks, with the error's name
// in e, so Go never waits for an answer that cannot come.
var hookJS = strings.Replace(`(()=>{if(window.__gt)return;window.__gt=1;let n=0;const re=new RegExp(ANSWER_RE);const emit=o=>{try{__gptEmit(JSON.stringify(o))}catch(e){}};const of=window.fetch;window.fetch=async function(...a){const r=await of.apply(this,a);try{const q=a[0];const u=String(q&&q.url||q);const me=String(a[1]&&a[1].method||q&&q.method||'GET').toUpperCase();if(re.test(new URL(u,location.href).pathname)&&r.body){const i=++n;const [x,y]=r.body.tee();const rd=y.getReader();const dec=new TextDecoder();(async()=>{let err='';try{emit({k:'start',i,u,m:me,s:r.status});for(;;){const {done,value}=await rd.read();if(done)break;emit({k:'chunk',i,d:dec.decode(value,{stream:true})})}}catch(e){err=(e&&e.name)||'Error'}finally{emit({k:'end',i,e:err})}})();return new Response(x,{status:r.status,statusText:r.statusText,headers:r.headers});}}catch(e){}return r;};})()`, "ANSWER_RE", strconv.Quote(answerPath), 1)

// bridgeJS is window.__gpt: backend calls made by fetch inside the page, with
// the Bearer token from /api/auth/session. The token stays in the page; only
// response bodies (as text) and the sign-in state go back to Go.
const bridgeJS = `(()=>{if(window.__gpt)return;
let tok=null,mail='',exp=0;
async function sess(force){
  if(!force&&tok&&Date.now()<exp)return;
  const r=await fetch('/api/auth/session',{credentials:'include'});
  if(!r.ok){tok=null;mail='';return}
  const j=await r.json();
  tok=j.accessToken||null;mail=(j.user&&j.user.email)||'';exp=Date.now()+300000;
}
const okMethod=new Set(['GET','POST','PATCH','DELETE']);
async function api(path,method,body){
  method=method||'GET';
  if(typeof path!=='string'||!path.startsWith('/backend-api/')||/\.\.|%2e|\\/i.test(path))throw new Error('refused request: only ChatGPT backend paths');
  if(!okMethod.has(method))throw new Error('refused request: method '+method);
  await sess(false);
  if(!tok)throw new Error('not signed in');
  const go=()=>{const o={method,credentials:'include',headers:{Authorization:'Bearer '+tok}};
    if(body!=null){o.headers['Content-Type']='application/json';o.body=body}
    return fetch(path,o)};
  let r=await go();
  if(r.status===401){await sess(true);if(!tok)throw new Error('not signed in');r=await go()}
  if(!r.ok)throw new Error('ChatGPT answered HTTP '+r.status+' for '+path.split('?')[0].replace(/[0-9a-f-]{30,}/g,'ID'));
  return r;
}
window.__gpt={
  session:async()=>{await sess(true);return {signedIn:!!tok,email:mail}},
  conversations:async(offset,limit)=>(await api('/backend-api/conversations?offset='+offset+'&limit='+limit+'&order=updated')).text(),
  conversation:async(id)=>(await api('/backend-api/conversation/'+encodeURIComponent(id))).text(),
  models:async()=>(await api('/backend-api/models')).text(),
  request:async(method,path,body)=>(await api(path,method,body)).text(),
  put:async(addr,mime,b64)=>{
    const u=new URL(addr);
    if(u.protocol!=='https:'||!u.hostname.endsWith('.oaiusercontent.com'))throw new Error('refused upload address');
    const bin=atob(b64);const b=new Uint8Array(bin.length);for(let i=0;i<bin.length;i++)b[i]=bin.charCodeAt(i);
    const r=await fetch(u,{method:'PUT',headers:{'x-ms-version':'2020-04-08','x-ms-blob-type':'BlockBlob','x-ms-blob-content-type':mime,'Content-Type':mime},body:b});
    if(!r.ok)throw new Error('the file store answered HTTP '+r.status);
    return 'ok';
  },
  image:async(id)=>{
    if(!/^file[-_][A-Za-z0-9]+$/.test(id))throw new Error('not a ChatGPT file id');
    const j=await (await api('/backend-api/files/download/'+id)).json();
    if(!j||typeof j.download_url!=='string')throw new Error('ChatGPT gave no address for the image');
    const u=new URL(j.download_url,location.href);
    const same=u.origin===location.origin;
    if(!same&&!(u.protocol==='https:'&&u.hostname.endsWith('.oaiusercontent.com')))throw new Error('refused image address');
    const r=await fetch(u,{credentials:same?'include':'omit'});
    if(!r.ok)throw new Error('ChatGPT answered HTTP '+r.status+' for the image');
    const b=new Uint8Array(await r.arrayBuffer());let s='';
    for(let i=0;i<b.length;i+=32768)s+=String.fromCharCode.apply(null,b.subarray(i,i+32768));
    return btoa(s);
  },
  synthesize:async(cid,mid,voice)=>{
    const r=await api('/backend-api/synthesize?message_id='+encodeURIComponent(mid)+'&conversation_id='+encodeURIComponent(cid)+(voice?'&voice='+encodeURIComponent(voice):'')+'&format=aac');
    const b=new Uint8Array(await r.arrayBuffer());let s='';
    for(let i=0;i<b.length;i+=32768)s+=String.fromCharCode.apply(null,b.subarray(i,i+32768));
    return btoa(s);
  },
};})()`

// formJS is the composer's form that is on screen: the page also holds a
// second, empty one (0 x 0) that comes first in the document.
const formJS = `([...document.querySelectorAll('form')].find(f=>f.getBoundingClientRect().width>0)||document.querySelector('form'))`

// readyJS describes the page: loaded, behind a Cloudflare check, composer or
// login button present.
const readyJS = `JSON.stringify({rs:document.readyState,host:location.host,cf:/just a moment/i.test(document.title||''),composer:!!document.querySelector('#prompt-textarea,form [contenteditable="true"]'),login:!!document.querySelector('[data-testid="login-button"],a[href*="/auth/login"]')})`

// focusJS puts the cursor in the composer: only an editor inside the
// composer's form. An answer can hold its own editor (a writing block,
// measured live 2026-10-13), and text typed there never reaches Send.
const focusJS = `(()=>{const f=` + formJS + `;const vis=f&&[...f.querySelectorAll('#prompt-textarea,[contenteditable="true"]')].find(x=>x.getBoundingClientRect().width>0);const e=vis||` + composerJS + `;if(!e)return false;e.focus();return document.activeElement===e})()`

// composerStateJS counts the file tiles on the composer and its text.
const composerStateJS = `(()=>{const c=` + composerJS + `;const f=` + formJS + `;return JSON.stringify({tiles:f?f.querySelectorAll('[aria-label^="Remove "]').length:0,text:c?c.innerText.trim().length:0})})()`

// removeFilesJS clicks every "Remove NAME" button of the composer and
// answers how many it clicked.
const removeFilesJS = `(()=>{const f=` + formJS + `;if(!f)return 0;const l=[...f.querySelectorAll('[aria-label^="Remove "]')];l.forEach(b=>b.click());return l.length})()`

// clickSendJS clicks the Send button of the form on screen once it is
// enabled. A project page holds a hidden form first whose Send button never
// enables (measured live 2026-10-13).
const clickSendJS = `(()=>{const f=` + formJS + `||document;const b=f.querySelector('button[aria-label="Send"]')||f.querySelector('[data-testid="send-button"]')||f.querySelector('button[type=submit]');if(!b||b.disabled)return false;b.click();return true})()`

// clickStopJS clicks the stop button while an answer streams.
const clickStopJS = `(()=>{const b=document.querySelector('[data-testid="stop-button"]')||document.querySelector('button[aria-label*="Stop"]');if(!b)return false;b.click();return true})()`

// Labels of the page's buttons that dictation and voice mode use (measured
// live 2026-10-11).
const (
	labelDictate         = "Dictate"
	labelStopDictation   = "Stop dictation" // puts the words into the composer
	labelCancelDictation = "Cancel dictation"
	labelStartVoice      = "Start Voice" // only on normal chats with an empty composer
	labelEndVoice        = "End Voice"
	labelMicOff          = "Turn off microphone" // shown while the mic is on
	labelMicOn           = "Turn on microphone"  // shown while muted (and while connecting)
	labelTempOn          = "Temporary chat"      // on a normal new chat: turns it temporary
	labelTempOff         = "Turn off temporary chat"
)

// newChatJS clicks the app's New chat button (the one shown; the sidebar
// and the header each have one). It answers "ok" or "none".
const newChatJS = `(()=>{const b=[...document.querySelectorAll('button[aria-label="New chat"],a[aria-label="New chat"]')].find(b=>b.getBoundingClientRect().width>0&&!b.disabled);if(!b)return 'none';b.click();return 'ok'})()`

// routeJS moves the app to path without loading a document: a click on
// the app's own link to it when one is shown (the sidebar), else the
// router's way, pushState plus popstate (measured live 2026-10-11: the app
// shows the route and keeps the document). It answers "here", "link" or
// "pushed".
func routeJS(path string) string {
	q := strconv.Quote(path)
	return `(()=>{const want=` + q + `;if(location.pathname+location.search===want)return 'here';const a=[...document.querySelectorAll('a[href='+JSON.stringify(want)+']')].find(a=>a.getBoundingClientRect().width>0);if(a){a.click();return 'link'}history.pushState(history.state,'',want);dispatchEvent(new PopStateEvent('popstate',{state:history.state}));return 'pushed'})()`
}

// composerJS finds the composer (a ProseMirror contenteditable in the
// form), never another editor of the page such as a writing block.
const composerJS = `((` + formJS + `)?.querySelector('[contenteditable="true"]')||document.querySelector('#prompt-textarea[contenteditable="true"]'))`

// clearComposerJS empties the composer. ChatGPT keeps a draft per chat, and
// Start Voice is only shown while the composer is empty.
const clearComposerJS = `(()=>{const c=` + composerJS + `;if(!c)return false;c.focus();document.execCommand('selectAll');document.execCommand('delete');return true})()`

// composerTextJS reads the composer's text.
const composerTextJS = `(()=>{const c=` + composerJS + `;return c?c.innerText:''})()`

// clickJS clicks the button with this aria-label (outside the sidebar).
// It answers "ok", "disabled" or "none".
func clickJS(label string) string {
	return `(()=>{const b=[...document.querySelectorAll('button[aria-label=` + strconv.Quote(label) + `]')].find(b=>!b.closest('nav'));if(!b)return 'none';if(b.disabled)return 'disabled';b.click();return 'ok'})()`
}

// presentJS is the list of labels in the Set want that are on buttons
// outside the sidebar now. Only these labels leave the page, never a
// conversation title. buttonsJS and voiceJS both use it.
const presentJS = `[...new Set([...document.querySelectorAll('button[aria-label]')].filter(b=>!b.closest('nav')).map(b=>b.getAttribute('aria-label')).filter(l=>want.has(l)))]`

// buttonsJS lists which of the labels are on buttons now (as a JSON array
// string).
func buttonsJS(labels ...string) string {
	q, _ := json.Marshal(labels)
	return `(()=>{const want=new Set(` + string(q) + `);return JSON.stringify(` + presentJS + `)})()`
}

// pageJS describes where the page is: its path, address and whether it is
// a temporary chat.
const pageJS = `JSON.stringify({p:location.pathname,h:location.href,temp:new URLSearchParams(location.search).get('temporary-chat')==='true'})`

// voiceJS watches the page during voice mode and emits {k:'voice'} through
// __gptEmit, debounced 150 ms: the path, which voice buttons are present
// (b), and each "You said:" / "ChatGPT said:" unit (u: label, role
// attribute, its text with the label). Unchanged snapshots are not sent,
// but every 3 s one is, so Go notices a page that lost the observer.
var voiceJS = strings.Replace(strings.Replace(`(()=>{if(window.__gptVoice)window.__gptVoice.off();
const emit=o=>{try{__gptEmit(JSON.stringify(o))}catch(e){}};
const want=new Set(VOICE_LABELS);
let last='',timer=0;
const snap=()=>{timer=0;
 const b=PRESENT;
 const u=[...document.querySelectorAll('main h4')].map(h=>({l:(h.innerText||'').trim(),r:h.getAttribute('data-conversation-role')||'',t:h.parentElement?h.parentElement.innerText:''})).filter(x=>/ said:$/.test(x.l));
 const o={k:'voice',p:location.pathname,b,u};
 const s=JSON.stringify(o);if(s===last)return;last=s;emit(o)};
const kick=()=>{if(!timer)timer=setTimeout(snap,150)};
const mo=new MutationObserver(kick);
mo.observe(document.body,{subtree:true,childList:true,characterData:true,attributes:true,attributeFilter:['aria-label']});
const keep=setInterval(()=>{last='';kick()},3000);
window.__gptVoice={off:()=>{mo.disconnect();clearInterval(keep);clearTimeout(timer);window.__gptVoice=null}};
kick();return true})()`, "VOICE_LABELS", voiceLabels(), 1), "PRESENT", presentJS, 1)

func voiceLabels() string {
	q, _ := json.Marshal(voiceButtons)
	return string(q)
}

const voiceOffJS = `(()=>{if(window.__gptVoice)window.__gptVoice.off();return true})()`

// micWatchJS is the page's own guard for the microphone. gpttui sets
// __gptBeat every few seconds while it is connected (see heartbeat); when
// the beats stop for 20 s (gpttui was killed, the terminal died), the page
// ends voice mode and cancels dictation by itself, so a hidden browser never
// keeps listening on its own.
var micWatchJS = strings.NewReplacer("END_VOICE", strconv.Quote(labelEndVoice), "CANCEL_DICTATION", strconv.Quote(labelCancelDictation)).Replace(`(()=>{if(window.__gw)return;window.__gw=1;setInterval(()=>{const b=window.__gptBeat;if(!b||Date.now()-b<20000)return;for(const el of document.querySelectorAll('button[aria-label]')){const l=el.getAttribute('aria-label');if(l===END_VOICE||l===CANCEL_DICTATION)el.click()}},3000)})()`)

// beatJS marks gpttui as alive for micWatchJS.
const beatJS = `window.__gptBeat=Date.now()`
