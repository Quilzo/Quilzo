(function(d,n,w){"use strict"
var on=addEventListener,q=function(s){return d.querySelector(s)},go=d.documentElement.classList,own="form[method*=post i],[data-box],.qz-ask,.qz-panel,audio,video",pulled,late,left
if(!matchMedia(q('[href="/native.css"]').media).matches)return
function busy(is){clearTimeout(late);go.toggle("qz-go",is);if(is)late=setTimeout(busy,8000,false)}
function seen(){if(d.visibilityState=="visible"&&n.clearAppBadge)n.clearAppBadge().catch(function(){})}
function net(){var p=q(".qz-net");if(p)p.textContent=n.onLine?"":p.dataset.say}
function again(){if(!q(own))fetch(location.href,{method:"HEAD",cache:"no-store"}).then(function(){location.reload()},function(){setTimeout(again,5000)})}
seen();on("visibilitychange",function(){seen();if(d.hidden)left=Date.now();else if(left&&Date.now()-left>6e5&&n.onLine&&(location.pathname=="/"||q(".qz-tabs [aria-current]"))&&!q(own))location.reload()})
on("DOMContentLoaded",net);on("offline",net);on("online",net)
if(!n.onLine)on("online",again,{once:true})
on("pageshow",function(){busy(false)})
on("submit",function(e){if(!e.defaultPrevented)busy(true)})
on("click",function(e){var a=e.target.closest&&e.target.closest("a[href]"),v=w.navigation,was
if(e.target==d.documentElement){a=d.elementFromPoint(e.clientX,e.clientY);a=a&&a.closest("a,button,input,label,summary");if(a)a.click();return}
if(!a||e.defaultPrevented||e.button||e.metaKey||e.ctrlKey||e.shiftKey||e.altKey||a.target||a.hasAttribute("download")||a.origin!=location.origin)return
if(a.pathname==location.pathname&&a.search==location.search&&a.hash)return
if(a.parentNode.className=="qz-back"&&v&&v.currentEntry)was=v.entries().slice(0,v.currentEntry.index).reverse().find(function(p){return new URL(p.url).pathname!=location.pathname})
if(was){e.preventDefault();v.traverseTo(was.key)}
busy(true)})
on("keydown",function(e){var t=(e.ctrlKey||e.metaKey)&&!e.altKey&&!e.shiftKey&&/^[1-5]$/.test(e.key)&&q('.qz-tabs [accesskey="'+e.key+'"]');if(t){e.preventDefault();t.click()}})
on("pagereveal",function(e){var a=w.navigation&&navigation.activation,v=e.viewTransition,t=v&&v.types
if(v){v.ready.catch(function(){});on("pointerdown",function(){v.skipTransition()},{once:true})}
if(t&&a&&a.from)t.add(a.navigationType=="traverse"&&a.from.index>a.entry.index?"qz-out":q(".qz-back")?"qz-in":"qz-tab")})
if(n.standalone){on("touchmove",function(){pulled=scrollY<-80},{passive:true})
on("touchend",function(){if(pulled){busy(true);location.reload()}})}
})(document,navigator,window)