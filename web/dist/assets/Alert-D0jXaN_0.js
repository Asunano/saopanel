import{aZ as O,C as K,F as U,ar as $,aA as q,ao as D,aU as h,aK as b,ap as x,aq as c,aB as T,a_ as Z,d as G,N as a,aV as J,at as Q,au as H,aE as X,p as W,aw as Y,r as ee,U as oe,aW as re,as as ne,a$ as te,aN as se,b0 as ie,b1 as le,av as u}from"./index-Cv5q0Imv.js";function ve(e){return typeof e=="string"?e.endsWith("px")?Number(e.slice(0,e.length-2)):Number(e):e}function me(e){if(e!=null)return typeof e=="number"?`${e}px`:e.endsWith("px")?e:`${e}px`}function ae(e,o){const r=e.trim().split(/\s+/g),n={top:r[0]};switch(r.length){case 1:n.right=r[0],n.bottom=r[0],n.left=r[0];break;case 2:n.right=r[1],n.left=r[1],n.bottom=r[0];break;case 3:n.right=r[1],n.bottom=r[2],n.left=r[1];break;case 4:n.right=r[1],n.bottom=r[2],n.left=r[3];break;default:throw new Error("[seemly/getMargin]:"+e+" is not a valid value.")}return o===void 0?n:n[o]}function ce(e,...o){if(Array.isArray(e))e.forEach(r=>ce(r,...o));else return e(...o)}function S(e){return e.some(o=>O(o)?!(o.type===K||o.type===U&&!S(o.children)):!0)?e:null}function de(e,o){return e&&S(e())||o()}function xe(e,o,r){return e&&S(e(o))||r(o)}function ue(e,o){const r=e&&S(e());return o(r||null)}function Ie(e){return!(e&&S(e()))}function ze(e){return e.replace(/#|\(|\)|,|\s|\./g,"_")}const{cubicBezierEaseInOut:w}=q;function ye({name:e="fade-in",enterDuration:o="0.2s",leaveDuration:r="0.2s",enterCubicBezier:n=w,leaveCubicBezier:s=w}={}){return[$(`&.${e}-transition-enter-active`,{transition:`all ${o} ${n}!important`}),$(`&.${e}-transition-leave-active`,{transition:`all ${r} ${s}!important`}),$(`&.${e}-transition-enter-from, &.${e}-transition-leave-to`,{opacity:0}),$(`&.${e}-transition-leave-from, &.${e}-transition-enter-to`,{opacity:1})]}const fe={iconMargin:"11px 8px 0 12px",iconMarginRtl:"11px 12px 0 8px",iconSize:"24px",closeIconSize:"16px",closeSize:"20px",closeMargin:"13px 14px 0 0",closeMarginRtl:"13px 0 0 14px",padding:"13px"};function ge(e){const{lineHeight:o,borderRadius:r,fontWeightStrong:n,baseColor:s,dividerColor:p,actionColor:E,textColor1:f,textColor2:l,closeColorHover:g,closeColorPressed:C,closeIconColor:v,closeIconColorHover:m,closeIconColorPressed:i,infoColor:t,successColor:I,warningColor:z,errorColor:y,fontSize:P}=e;return Object.assign(Object.assign({},fe),{fontSize:P,lineHeight:o,titleFontWeight:n,borderRadius:r,border:`1px solid ${p}`,color:E,titleTextColor:f,iconColor:l,contentTextColor:l,closeBorderRadius:r,closeColorHover:g,closeColorPressed:C,closeIconColor:v,closeIconColorHover:m,closeIconColorPressed:i,borderInfo:`1px solid ${h(s,b(t,{alpha:.25}))}`,colorInfo:h(s,b(t,{alpha:.08})),titleTextColorInfo:f,iconColorInfo:t,contentTextColorInfo:l,closeColorHoverInfo:g,closeColorPressedInfo:C,closeIconColorInfo:v,closeIconColorHoverInfo:m,closeIconColorPressedInfo:i,borderSuccess:`1px solid ${h(s,b(I,{alpha:.25}))}`,colorSuccess:h(s,b(I,{alpha:.08})),titleTextColorSuccess:f,iconColorSuccess:I,contentTextColorSuccess:l,closeColorHoverSuccess:g,closeColorPressedSuccess:C,closeIconColorSuccess:v,closeIconColorHoverSuccess:m,closeIconColorPressedSuccess:i,borderWarning:`1px solid ${h(s,b(z,{alpha:.33}))}`,colorWarning:h(s,b(z,{alpha:.08})),titleTextColorWarning:f,iconColorWarning:z,contentTextColorWarning:l,closeColorHoverWarning:g,closeColorPressedWarning:C,closeIconColorWarning:v,closeIconColorHoverWarning:m,closeIconColorPressedWarning:i,borderError:`1px solid ${h(s,b(y,{alpha:.25}))}`,colorError:h(s,b(y,{alpha:.08})),titleTextColorError:f,iconColorError:y,contentTextColorError:l,closeColorHoverError:g,closeColorPressedError:C,closeIconColorError:v,closeIconColorHoverError:m,closeIconColorPressedError:i})}const he={common:D,self:ge},be=x("alert",`
 line-height: var(--n-line-height);
 border-radius: var(--n-border-radius);
 position: relative;
 transition: background-color .3s var(--n-bezier);
 background-color: var(--n-color);
 text-align: start;
 word-break: break-word;
`,[c("border",`
 border-radius: inherit;
 position: absolute;
 left: 0;
 right: 0;
 top: 0;
 bottom: 0;
 transition: border-color .3s var(--n-bezier);
 border: var(--n-border);
 pointer-events: none;
 `),T("closable",[x("alert-body",[c("title",`
 padding-right: 24px;
 `)])]),c("icon",{color:"var(--n-icon-color)"}),x("alert-body",{padding:"var(--n-padding)"},[c("title",{color:"var(--n-title-text-color)"}),c("content",{color:"var(--n-content-text-color)"})]),Z({originalTransition:"transform .3s var(--n-bezier)",enterToProps:{transform:"scale(1)"},leaveToProps:{transform:"scale(0.9)"}}),c("icon",`
 position: absolute;
 left: 0;
 top: 0;
 align-items: center;
 justify-content: center;
 display: flex;
 width: var(--n-icon-size);
 height: var(--n-icon-size);
 font-size: var(--n-icon-size);
 margin: var(--n-icon-margin);
 `),c("close",`
 transition:
 color .3s var(--n-bezier),
 background-color .3s var(--n-bezier);
 position: absolute;
 right: 0;
 top: 0;
 margin: var(--n-close-margin);
 `),T("show-icon",[x("alert-body",{paddingLeft:"calc(var(--n-icon-margin-left) + var(--n-icon-size) + var(--n-icon-margin-right))"})]),T("right-adjust",[x("alert-body",{paddingRight:"calc(var(--n-close-size) + var(--n-padding) + 2px)"})]),x("alert-body",`
 border-radius: var(--n-border-radius);
 transition: border-color .3s var(--n-bezier);
 `,[c("title",`
 transition: color .3s var(--n-bezier);
 font-size: 16px;
 line-height: 19px;
 font-weight: var(--n-title-font-weight);
 `,[$("& +",[c("content",{marginTop:"9px"})])]),c("content",{transition:"color .3s var(--n-bezier)",fontSize:"var(--n-font-size)"})]),c("icon",{transition:"color .3s var(--n-bezier)"})]),pe=Object.assign(Object.assign({},H.props),{title:String,showIcon:{type:Boolean,default:!0},type:{type:String,default:"default"},bordered:{type:Boolean,default:!0},closable:Boolean,onClose:Function,onAfterLeave:Function,onAfterHide:Function}),$e=G({name:"Alert",inheritAttrs:!1,props:pe,setup(e){const{mergedClsPrefixRef:o,mergedBorderedRef:r,inlineThemeDisabled:n,mergedRtlRef:s}=Q(e),p=H("Alert","-alert",be,he,e,o),E=X("Alert",s,o),f=W(()=>{const{common:{cubicBezierEaseInOut:i},self:t}=p.value,{fontSize:I,borderRadius:z,titleFontWeight:y,lineHeight:P,iconSize:A,iconMargin:R,iconMarginRtl:B,closeIconSize:_,closeBorderRadius:k,closeSize:M,closeMargin:N,closeMarginRtl:L,padding:V}=t,{type:d}=e,{left:j,right:F}=ae(R);return{"--n-bezier":i,"--n-color":t[u("color",d)],"--n-close-icon-size":_,"--n-close-border-radius":k,"--n-close-color-hover":t[u("closeColorHover",d)],"--n-close-color-pressed":t[u("closeColorPressed",d)],"--n-close-icon-color":t[u("closeIconColor",d)],"--n-close-icon-color-hover":t[u("closeIconColorHover",d)],"--n-close-icon-color-pressed":t[u("closeIconColorPressed",d)],"--n-icon-color":t[u("iconColor",d)],"--n-border":t[u("border",d)],"--n-title-text-color":t[u("titleTextColor",d)],"--n-content-text-color":t[u("contentTextColor",d)],"--n-line-height":P,"--n-border-radius":z,"--n-font-size":I,"--n-title-font-weight":y,"--n-icon-size":A,"--n-icon-margin":R,"--n-icon-margin-rtl":B,"--n-close-size":M,"--n-close-margin":N,"--n-close-margin-rtl":L,"--n-padding":V,"--n-icon-margin-left":j,"--n-icon-margin-right":F}}),l=n?Y("alert",W(()=>e.type[0]),f,e):void 0,g=ee(!0),C=()=>{const{onAfterLeave:i,onAfterHide:t}=e;i&&i(),t&&t()};return{rtlEnabled:E,mergedClsPrefix:o,mergedBordered:r,visible:g,handleCloseClick:()=>{var i;Promise.resolve((i=e.onClose)===null||i===void 0?void 0:i.call(e)).then(t=>{t!==!1&&(g.value=!1)})},handleAfterLeave:()=>{C()},mergedTheme:p,cssVars:n?void 0:f,themeClass:l?.themeClass,onRender:l?.onRender}},render(){var e;return(e=this.onRender)===null||e===void 0||e.call(this),a(J,{onAfterLeave:this.handleAfterLeave},{default:()=>{const{mergedClsPrefix:o,$slots:r}=this,n={class:[`${o}-alert`,this.themeClass,this.closable&&`${o}-alert--closable`,this.showIcon&&`${o}-alert--show-icon`,!this.title&&this.closable&&`${o}-alert--right-adjust`,this.rtlEnabled&&`${o}-alert--rtl`],style:this.cssVars,role:"alert"};return this.visible?a("div",Object.assign({},oe(this.$attrs,n)),this.closable&&a(re,{clsPrefix:o,class:`${o}-alert__close`,onClick:this.handleCloseClick}),this.bordered&&a("div",{class:`${o}-alert__border`}),this.showIcon&&a("div",{class:`${o}-alert__icon`,"aria-hidden":"true"},de(r.icon,()=>[a(ne,{clsPrefix:o},{default:()=>{switch(this.type){case"success":return a(le,null);case"info":return a(ie,null);case"warning":return a(se,null);case"error":return a(te,null);default:return null}}})])),a("div",{class:[`${o}-alert-body`,this.mergedBordered&&`${o}-alert-body--bordered`]},ue(r.header,s=>{const p=s||this.title;return p?a("div",{class:`${o}-alert-body__title`},p):null}),r.default&&a("div",{class:`${o}-alert-body__content`},r))):null}})}});export{$e as N,de as a,xe as b,ce as c,ve as d,ze as e,ye as f,ae as g,Ie as i,me as p,ue as r};
