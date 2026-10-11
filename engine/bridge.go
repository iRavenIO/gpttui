package engine

import (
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
async function api(path){
  await sess(false);
  if(!tok)throw new Error('not signed in');
  let r=await fetch(path,{credentials:'include',headers:{Authorization:'Bearer '+tok}});
  if(r.status===401){await sess(true);if(!tok)throw new Error('not signed in');
    r=await fetch(path,{credentials:'include',headers:{Authorization:'Bearer '+tok}})}
  if(!r.ok)throw new Error('ChatGPT answered HTTP '+r.status+' for '+path.split('?')[0].replace(/[0-9a-f-]{30,}/g,'ID'));
  return r;
}
window.__gpt={
  session:async()=>{await sess(true);return {signedIn:!!tok,email:mail}},
  conversations:async(offset,limit)=>(await api('/backend-api/conversations?offset='+offset+'&limit='+limit+'&order=updated')).text(),
  conversation:async(id)=>(await api('/backend-api/conversation/'+encodeURIComponent(id))).text(),
  models:async()=>(await api('/backend-api/models')).text(),
  synthesize:async(cid,mid,voice)=>{
    const r=await api('/backend-api/synthesize?message_id='+encodeURIComponent(mid)+'&conversation_id='+encodeURIComponent(cid)+'&voice='+encodeURIComponent(voice)+'&format=aac');
    const b=new Uint8Array(await r.arrayBuffer());let s='';
    for(let i=0;i<b.length;i+=32768)s+=String.fromCharCode.apply(null,b.subarray(i,i+32768));
    return btoa(s);
  },
};})()`

// readyJS describes the page: loaded, behind a Cloudflare check, composer or
// login button present.
const readyJS = `JSON.stringify({rs:document.readyState,host:location.host,cf:/just a moment/i.test(document.title||''),composer:!!document.querySelector('#prompt-textarea,form [contenteditable="true"]'),login:!!document.querySelector('[data-testid="login-button"],a[href*="/auth/login"]')})`

// focusJS puts the cursor in the composer.
const focusJS = `(()=>{const e=document.querySelector('#prompt-textarea')||document.querySelector('form [contenteditable="true"]')||document.querySelector('[contenteditable="true"]');if(!e)return false;e.focus();return true})()`

// clickSendJS clicks the Send button once it is enabled.
const clickSendJS = `(()=>{const b=document.querySelector('button[aria-label="Send"]')||document.querySelector('[data-testid="send-button"]')||document.querySelector('form button[type=submit]');if(!b||b.disabled)return false;b.click();return true})()`

// clickStopJS clicks the stop button while an answer streams.
const clickStopJS = `(()=>{const b=document.querySelector('[data-testid="stop-button"]')||document.querySelector('button[aria-label*="Stop"]');if(!b)return false;b.click();return true})()`
