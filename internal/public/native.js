(function(d,n,w){"use strict"
if("serviceWorker"in n)n.serviceWorker.register("/sw.js")
if(!n.standalone&&!matchMedia("(display-mode:standalone),(display-mode:minimal-ui),(display-mode:window-controls-overlay)").matches)return
var on=addEventListener,go=d.documentElement.classList,q=function(s){return d.querySelector(s)},pulled=0,late
function busy(is){clearTimeout(late);go.toggle("qz-go",is);if(is)late=setTimeout(busy,8000,false)}
function seen(){if(d.visibilityState=="visible"&&n.clearAppBadge)n.clearAppBadge().catch(function(){})}
function net(){var p=q(".qz-net");if(p)p.textContent=n.onLine?"":p.dataset.say}
seen();d.addEventListener("visibilitychange",seen)
d.addEventListener("DOMContentLoaded",net);on("offline",net)
on("online",function(){net();if(q(".qz-offline"))location.reload()})
on("pageshow",function(){busy(false)})
on("submit",function(e){if(!e.defaultPrevented)busy(true)})
on("click",function(e){var a=e.target.closest&&e.target.closest("a[href]"),v=w.navigation,was
if(!a||e.defaultPrevented||e.button||e.metaKey||e.ctrlKey||e.shiftKey||e.altKey||a.target||a.hasAttribute("download")||a.origin!=location.origin)return
if(a.pathname==location.pathname&&a.search==location.search&&a.hash)return
if(a.className=="qz-back"&&v&&v.currentEntry)was=v.entries().slice(0,v.currentEntry.index).reverse().find(function(p){return new URL(p.url).pathname!=location.pathname})
if(was){e.preventDefault();v.traverseTo(was.key)}
busy(true)})
on("keydown",function(e){if((e.ctrlKey||e.metaKey)&&!e.altKey&&!e.shiftKey&&/^[1-5]$/.test(e.key)){var t=q('.qz-tabs [accesskey="'+e.key+'"]');if(t){e.preventDefault();t.click()}}})
on("pagereveal",function(e){var a=w.navigation&&navigation.activation,t=e.viewTransition&&e.viewTransition.types
if(t&&a&&a.from)t.add(a.navigationType=="traverse"&&a.from.index>a.entry.index?"qz-out":q(".qz-back")?"qz-in":"qz-tab")})
if(n.standalone){on("touchmove",function(){pulled=scrollY<-80},{passive:true})
on("touchend",function(){if(pulled){busy(true);location.reload()}})}
})(document,navigator,window)
