import{p as $,ao as ae,aK as p,ap as P,aB as _,aq as B,aC as T,ar as M,d as J,N as k,aW as _e,r as w,at as le,au as R,J as Se,O as $e,aE as Ie,av as C,aw as ie,G as Pe,aD as Be,az as Me,aG as we,q as He,aX as Te,c as z,b as Re,h as ee,u as q,e as A,a as c,F as X,v as oe,t as m,f as Y,k as I,o as x,x as se,aY as Ee,l as re}from"./index-Cv5q0Imv.js";import{_ as Ne}from"./AppIcon.vue_vue_type_script_setup_true_lang-SFEftXgq.js";import{r as te,g as We,e as ne,c as Oe,f as je,p as Fe,N as Ve}from"./Alert-D0jXaN_0.js";function Le(s,l){return $(()=>{for(const o of l)if(s[o]!==void 0)return s[o];return s[l[l.length-1]]})}const De={closeIconSizeTiny:"12px",closeIconSizeSmall:"12px",closeIconSizeMedium:"14px",closeIconSizeLarge:"14px",closeSizeTiny:"16px",closeSizeSmall:"16px",closeSizeMedium:"18px",closeSizeLarge:"18px",padding:"0 7px",closeMargin:"0 0 0 4px"};function Ue(s){const{textColor2:l,primaryColorHover:o,primaryColorPressed:h,primaryColor:i,infoColor:d,successColor:g,warningColor:u,errorColor:n,baseColor:v,borderColor:b,opacityDisabled:f,tagColor:y,closeIconColor:a,closeIconColorHover:e,closeIconColorPressed:t,borderRadiusSmall:r,fontSizeMini:S,fontSizeTiny:E,fontSizeSmall:N,fontSizeMedium:W,heightMini:O,heightTiny:j,heightSmall:F,heightMedium:V,closeColorHover:L,closeColorPressed:D,buttonColor2Hover:U,buttonColor2Pressed:K,fontWeightStrong:G}=s;return Object.assign(Object.assign({},De),{closeBorderRadius:r,heightTiny:O,heightSmall:j,heightMedium:F,heightLarge:V,borderRadius:r,opacityDisabled:f,fontSizeTiny:S,fontSizeSmall:E,fontSizeMedium:N,fontSizeLarge:W,fontWeightStrong:G,textColorCheckable:l,textColorHoverCheckable:l,textColorPressedCheckable:l,textColorChecked:v,colorCheckable:"#0000",colorHoverCheckable:U,colorPressedCheckable:K,colorChecked:i,colorCheckedHover:o,colorCheckedPressed:h,border:`1px solid ${b}`,textColor:l,color:y,colorBordered:"rgb(250, 250, 252)",closeIconColor:a,closeIconColorHover:e,closeIconColorPressed:t,closeColorHover:L,closeColorPressed:D,borderPrimary:`1px solid ${p(i,{alpha:.3})}`,textColorPrimary:i,colorPrimary:p(i,{alpha:.12}),colorBorderedPrimary:p(i,{alpha:.1}),closeIconColorPrimary:i,closeIconColorHoverPrimary:i,closeIconColorPressedPrimary:i,closeColorHoverPrimary:p(i,{alpha:.12}),closeColorPressedPrimary:p(i,{alpha:.18}),borderInfo:`1px solid ${p(d,{alpha:.3})}`,textColorInfo:d,colorInfo:p(d,{alpha:.12}),colorBorderedInfo:p(d,{alpha:.1}),closeIconColorInfo:d,closeIconColorHoverInfo:d,closeIconColorPressedInfo:d,closeColorHoverInfo:p(d,{alpha:.12}),closeColorPressedInfo:p(d,{alpha:.18}),borderSuccess:`1px solid ${p(g,{alpha:.3})}`,textColorSuccess:g,colorSuccess:p(g,{alpha:.12}),colorBorderedSuccess:p(g,{alpha:.1}),closeIconColorSuccess:g,closeIconColorHoverSuccess:g,closeIconColorPressedSuccess:g,closeColorHoverSuccess:p(g,{alpha:.12}),closeColorPressedSuccess:p(g,{alpha:.18}),borderWarning:`1px solid ${p(u,{alpha:.35})}`,textColorWarning:u,colorWarning:p(u,{alpha:.15}),colorBorderedWarning:p(u,{alpha:.12}),closeIconColorWarning:u,closeIconColorHoverWarning:u,closeIconColorPressedWarning:u,closeColorHoverWarning:p(u,{alpha:.12}),closeColorPressedWarning:p(u,{alpha:.18}),borderError:`1px solid ${p(n,{alpha:.23})}`,textColorError:n,colorError:p(n,{alpha:.1}),colorBorderedError:p(n,{alpha:.08}),closeIconColorError:n,closeIconColorHoverError:n,closeIconColorPressedError:n,closeColorHoverError:p(n,{alpha:.12}),closeColorPressedError:p(n,{alpha:.18})})}const Ke={common:ae,self:Ue},Ge={color:Object,type:{type:String,default:"default"},round:Boolean,size:{type:String,default:"medium"},closable:Boolean,disabled:{type:Boolean,default:void 0}},qe=P("tag",`
 --n-close-margin: var(--n-close-margin-top) var(--n-close-margin-right) var(--n-close-margin-bottom) var(--n-close-margin-left);
 white-space: nowrap;
 position: relative;
 box-sizing: border-box;
 cursor: default;
 display: inline-flex;
 align-items: center;
 flex-wrap: nowrap;
 padding: var(--n-padding);
 border-radius: var(--n-border-radius);
 color: var(--n-text-color);
 background-color: var(--n-color);
 transition: 
 border-color .3s var(--n-bezier),
 background-color .3s var(--n-bezier),
 color .3s var(--n-bezier),
 box-shadow .3s var(--n-bezier),
 opacity .3s var(--n-bezier);
 line-height: 1;
 height: var(--n-height);
 font-size: var(--n-font-size);
`,[_("strong",`
 font-weight: var(--n-font-weight-strong);
 `),B("border",`
 pointer-events: none;
 position: absolute;
 left: 0;
 right: 0;
 top: 0;
 bottom: 0;
 border-radius: inherit;
 border: var(--n-border);
 transition: border-color .3s var(--n-bezier);
 `),B("icon",`
 display: flex;
 margin: 0 4px 0 0;
 color: var(--n-text-color);
 transition: color .3s var(--n-bezier);
 font-size: var(--n-avatar-size-override);
 `),B("avatar",`
 display: flex;
 margin: 0 6px 0 0;
 `),B("close",`
 margin: var(--n-close-margin);
 transition:
 background-color .3s var(--n-bezier),
 color .3s var(--n-bezier);
 `),_("round",`
 padding: 0 calc(var(--n-height) / 3);
 border-radius: calc(var(--n-height) / 2);
 `,[B("icon",`
 margin: 0 4px 0 calc((var(--n-height) - 8px) / -2);
 `),B("avatar",`
 margin: 0 6px 0 calc((var(--n-height) - 8px) / -2);
 `),_("closable",`
 padding: 0 calc(var(--n-height) / 4) 0 calc(var(--n-height) / 3);
 `)]),_("icon, avatar",[_("round",`
 padding: 0 calc(var(--n-height) / 3) 0 calc(var(--n-height) / 2);
 `)]),_("disabled",`
 cursor: not-allowed !important;
 opacity: var(--n-opacity-disabled);
 `),_("checkable",`
 cursor: pointer;
 box-shadow: none;
 color: var(--n-text-color-checkable);
 background-color: var(--n-color-checkable);
 `,[T("disabled",[M("&:hover","background-color: var(--n-color-hover-checkable);",[T("checked","color: var(--n-text-color-hover-checkable);")]),M("&:active","background-color: var(--n-color-pressed-checkable);",[T("checked","color: var(--n-text-color-pressed-checkable);")])]),_("checked",`
 color: var(--n-text-color-checked);
 background-color: var(--n-color-checked);
 `,[T("disabled",[M("&:hover","background-color: var(--n-color-checked-hover);"),M("&:active","background-color: var(--n-color-checked-pressed);")])])])]),Ae=Object.assign(Object.assign(Object.assign({},R.props),Ge),{bordered:{type:Boolean,default:void 0},checked:Boolean,checkable:Boolean,strong:Boolean,triggerClickOnClose:Boolean,onClose:[Array,Function],onMouseenter:Function,onMouseleave:Function,"onUpdate:checked":Function,onUpdateChecked:Function,internalCloseFocusable:{type:Boolean,default:!0},internalCloseIsButtonTag:{type:Boolean,default:!0},onCheckedChange:Function}),Xe=Pe("n-tag"),Ye=J({name:"Tag",props:Ae,setup(s){const l=w(null),{mergedBorderedRef:o,mergedClsPrefixRef:h,inlineThemeDisabled:i,mergedRtlRef:d}=le(s),g=R("Tag","-tag",qe,Ke,s,h);Se(Xe,{roundRef:$e(s,"round")});function u(){if(!s.disabled&&s.checkable){const{checked:a,onCheckedChange:e,onUpdateChecked:t,"onUpdate:checked":r}=s;t&&t(!a),r&&r(!a),e&&e(!a)}}function n(a){if(s.triggerClickOnClose||a.stopPropagation(),!s.disabled){const{onClose:e}=s;e&&Oe(e,a)}}const v={setTextContent(a){const{value:e}=l;e&&(e.textContent=a)}},b=Ie("Tag",d,h),f=$(()=>{const{type:a,size:e,color:{color:t,textColor:r}={}}=s,{common:{cubicBezierEaseInOut:S},self:{padding:E,closeMargin:N,borderRadius:W,opacityDisabled:O,textColorCheckable:j,textColorHoverCheckable:F,textColorPressedCheckable:V,textColorChecked:L,colorCheckable:D,colorHoverCheckable:U,colorPressedCheckable:K,colorChecked:G,colorCheckedHover:ce,colorCheckedPressed:de,closeBorderRadius:ue,fontWeightStrong:he,[C("colorBordered",a)]:pe,[C("closeSize",e)]:ge,[C("closeIconSize",e)]:ve,[C("fontSize",e)]:me,[C("height",e)]:Q,[C("color",a)]:be,[C("textColor",a)]:fe,[C("border",a)]:Ce,[C("closeIconColor",a)]:Z,[C("closeIconColorHover",a)]:ke,[C("closeIconColorPressed",a)]:ye,[C("closeColorHover",a)]:xe,[C("closeColorPressed",a)]:ze}}=g.value,H=We(N);return{"--n-font-weight-strong":he,"--n-avatar-size-override":`calc(${Q} - 8px)`,"--n-bezier":S,"--n-border-radius":W,"--n-border":Ce,"--n-close-icon-size":ve,"--n-close-color-pressed":ze,"--n-close-color-hover":xe,"--n-close-border-radius":ue,"--n-close-icon-color":Z,"--n-close-icon-color-hover":ke,"--n-close-icon-color-pressed":ye,"--n-close-icon-color-disabled":Z,"--n-close-margin-top":H.top,"--n-close-margin-right":H.right,"--n-close-margin-bottom":H.bottom,"--n-close-margin-left":H.left,"--n-close-size":ge,"--n-color":t||(o.value?pe:be),"--n-color-checkable":D,"--n-color-checked":G,"--n-color-checked-hover":ce,"--n-color-checked-pressed":de,"--n-color-hover-checkable":U,"--n-color-pressed-checkable":K,"--n-font-size":me,"--n-height":Q,"--n-opacity-disabled":O,"--n-padding":E,"--n-text-color":r||fe,"--n-text-color-checkable":j,"--n-text-color-checked":L,"--n-text-color-hover-checkable":F,"--n-text-color-pressed-checkable":V}}),y=i?ie("tag",$(()=>{let a="";const{type:e,size:t,color:{color:r,textColor:S}={}}=s;return a+=e[0],a+=t[0],r&&(a+=`a${ne(r)}`),S&&(a+=`b${ne(S)}`),o.value&&(a+="c"),a}),f,s):void 0;return Object.assign(Object.assign({},v),{rtlEnabled:b,mergedClsPrefix:h,contentRef:l,mergedBordered:o,handleClick:u,handleCloseClick:n,cssVars:i?void 0:f,themeClass:y?.themeClass,onRender:y?.onRender})},render(){var s,l;const{mergedClsPrefix:o,rtlEnabled:h,closable:i,color:{borderColor:d}={},round:g,onRender:u,$slots:n}=this;u?.();const v=te(n.avatar,f=>f&&k("div",{class:`${o}-tag__avatar`},f)),b=te(n.icon,f=>f&&k("div",{class:`${o}-tag__icon`},f));return k("div",{class:[`${o}-tag`,this.themeClass,{[`${o}-tag--rtl`]:h,[`${o}-tag--strong`]:this.strong,[`${o}-tag--disabled`]:this.disabled,[`${o}-tag--checkable`]:this.checkable,[`${o}-tag--checked`]:this.checkable&&this.checked,[`${o}-tag--round`]:g,[`${o}-tag--avatar`]:v,[`${o}-tag--icon`]:b,[`${o}-tag--closable`]:i}],style:this.cssVars,onClick:this.handleClick,onMouseenter:this.onMouseenter,onMouseleave:this.onMouseleave},b||v,k("span",{class:`${o}-tag__content`,ref:"contentRef"},(l=(s=this.$slots).default)===null||l===void 0?void 0:l.call(s)),!this.checkable&&i?k(_e,{clsPrefix:o,class:`${o}-tag__close`,disabled:this.disabled,onClick:this.handleCloseClick,focusable:this.internalCloseFocusable,round:g,isButtonTag:this.internalCloseIsButtonTag,absolute:!0}):null,!this.checkable&&this.mergedBordered?k("div",{class:`${o}-tag__border`,style:{borderColor:d}}):null)}});function Je(s){const{opacityDisabled:l,heightTiny:o,heightSmall:h,heightMedium:i,heightLarge:d,heightHuge:g,primaryColor:u,fontSize:n}=s;return{fontSize:n,textColor:u,sizeTiny:o,sizeSmall:h,sizeMedium:i,sizeLarge:d,sizeHuge:g,color:u,opacitySpinning:l}}const Qe={common:ae,self:Je},Ze=M([M("@keyframes spin-rotate",`
 from {
 transform: rotate(0);
 }
 to {
 transform: rotate(360deg);
 }
 `),P("spin-container",`
 position: relative;
 `,[P("spin-body",`
 position: absolute;
 top: 50%;
 left: 50%;
 transform: translateX(-50%) translateY(-50%);
 `,[je()])]),P("spin-body",`
 display: inline-flex;
 align-items: center;
 justify-content: center;
 flex-direction: column;
 `),P("spin",`
 display: inline-flex;
 height: var(--n-size);
 width: var(--n-size);
 font-size: var(--n-size);
 color: var(--n-color);
 `,[_("rotate",`
 animation: spin-rotate 2s linear infinite;
 `)]),P("spin-description",`
 display: inline-block;
 font-size: var(--n-font-size);
 color: var(--n-text-color);
 transition: color .3s var(--n-bezier);
 margin-top: 8px;
 `),P("spin-content",`
 opacity: 1;
 transition: opacity .3s var(--n-bezier);
 pointer-events: all;
 `,[_("spinning",`
 user-select: none;
 -webkit-user-select: none;
 pointer-events: none;
 opacity: var(--n-opacity-spinning);
 `)])]),eo={small:20,medium:18,large:16},oo=Object.assign(Object.assign({},R.props),{contentClass:String,contentStyle:[Object,String],description:String,stroke:String,size:{type:[String,Number],default:"medium"},show:{type:Boolean,default:!0},strokeWidth:Number,rotate:{type:Boolean,default:!0},spinning:{type:Boolean,validator:()=>!0,default:void 0},delay:Number}),so=J({name:"Spin",props:oo,setup(s){const{mergedClsPrefixRef:l,inlineThemeDisabled:o}=le(s),h=R("Spin","-spin",Ze,Qe,s,l),i=$(()=>{const{size:n}=s,{common:{cubicBezierEaseInOut:v},self:b}=h.value,{opacitySpinning:f,color:y,textColor:a}=b,e=typeof n=="number"?Fe(n):b[C("size",n)];return{"--n-bezier":v,"--n-opacity-spinning":f,"--n-size":e,"--n-color":y,"--n-text-color":a}}),d=o?ie("spin",$(()=>{const{size:n}=s;return typeof n=="number"?String(n):n[0]}),i,s):void 0,g=Le(s,["spinning","show"]),u=w(!1);return we(n=>{let v;if(g.value){const{delay:b}=s;if(b){v=window.setTimeout(()=>{u.value=!0},b),n(()=>{clearTimeout(v)});return}}u.value=g.value}),{mergedClsPrefix:l,active:u,mergedStrokeWidth:$(()=>{const{strokeWidth:n}=s;if(n!==void 0)return n;const{size:v}=s;return eo[typeof v=="number"?"medium":v]}),cssVars:o?void 0:i,themeClass:d?.themeClass,onRender:d?.onRender}},render(){var s,l;const{$slots:o,mergedClsPrefix:h,description:i}=this,d=o.icon&&this.rotate,g=(i||o.description)&&k("div",{class:`${h}-spin-description`},i||((s=o.description)===null||s===void 0?void 0:s.call(o))),u=o.icon?k("div",{class:[`${h}-spin-body`,this.themeClass]},k("div",{class:[`${h}-spin`,d&&`${h}-spin--rotate`],style:o.default?"":this.cssVars},o.icon()),g):k("div",{class:[`${h}-spin-body`,this.themeClass]},k(Be,{clsPrefix:h,style:o.default?"":this.cssVars,stroke:this.stroke,"stroke-width":this.mergedStrokeWidth,class:`${h}-spin`}),g);return(l=this.onRender)===null||l===void 0||l.call(this),o.default?k("div",{class:[`${h}-spin-container`,this.themeClass],style:this.cssVars},k("div",{class:[`${h}-spin-content`,this.active&&`${h}-spin-content--spinning`,this.contentClass],style:this.contentStyle},o),k(Me,{name:"fade-in-transition"},{default:()=>this.active?u:null})):u}}),ro={class:"page"},to={class:"cards"},no={class:"stat-head"},ao={class:"stat-icon"},lo={class:"stat-label"},io={class:"stat-value"},co={class:"stat-hint"},uo={key:0,class:"bar"},ho={class:"card"},po={class:"card-head"},go={class:"muted"},vo={key:0,class:"empty"},mo={key:1,class:"empty-state"},bo={key:2,class:"node-list"},fo={class:"node-main"},Co={class:"node-name"},ko={class:"muted small"},yo={class:"node-metrics"},xo={class:"node-status"},zo={class:"muted small"},_o={class:"foot muted small"},Po=J({__name:"HomeView",setup(s){const l=w([]),o=w(null),h=w(!0),i=w("");let d;const g=$(()=>l.value[0]);async function u(){try{const[e,t]=await Promise.all([re.nodes(),re.health()]);l.value=e.nodes,o.value=t,i.value=""}catch(e){i.value=e instanceof Error?e.message:"读取失败"}finally{h.value=!1}}He(()=>{u(),d=window.setInterval(u,1e4)}),Te(()=>{d&&window.clearInterval(d)});function n(e){if(!e||e<=0)return"—";const t=e/1024/1024;return t>=1024?(t/1024).toFixed(1)+" TB":t>=1?t.toFixed(1)+" GB":Math.round(e/1024)+" MB"}function v(e){return typeof e=="number"?e.toFixed(1)+"%":"—"}function b(e,t=2){return typeof e=="number"?e.toFixed(t):"—"}function f(e){if(!e||e<=0)return"—";const t=Math.floor(e/86400),r=Math.floor(e%86400/3600),S=Math.floor(e%3600/60);return t>0?`${t} 天 ${r} 小时`:r>0?`${r} 小时 ${S} 分`:`${S} 分钟`}function y(e){return typeof e!="number"?"—":e<5?"刚刚":e<60?`${Math.round(e)} 秒前`:e<3600?`${Math.round(e/60)} 分钟前`:`${Math.round(e/3600)} 小时前`}const a=$(()=>{const e=g.value?.snapshot,t=e?.cpu.cores&&e.cpu.cores>0?e.cpu.cores:1;return[{key:"load",icon:"speedometer",label:"负载",value:e?b(e.load.one):"—",hint:e?`5 分钟 ${b(e.load.five)} · 15 分钟 ${b(e.load.fifteen)}`:"等待节点上报",bar:e?Math.min(100,e.load.one/t*100):0,tone:"blue"},{key:"mem",icon:"cpu",label:"内存",value:e?v(e.mem.used_pct):"—",hint:e?`${n(e.mem.used_kb)} / ${n(e.mem.total_kb)}`:"等待节点上报",bar:e?e.mem.used_pct:0,tone:"violet"},{key:"disk",icon:"database",label:"磁盘",value:e?v(e.disk?.used_pct):"—",hint:e?`${n(e.disk?.used_kb)} / ${n(e.disk?.total_kb)}`:"等待节点上报",bar:e?e.disk?.used_pct??0:0,tone:"teal"},{key:"services",icon:"box",label:"服务",value:e?String(e.services.enabled):"—",hint:e?e.services.systemd?"systemd 已启用单元":"未检测到 systemd":"等待节点上报",bar:0,tone:"amber"}]});return(e,t)=>(x(),z("div",ro,[i.value?(x(),Re(q(Ve),{key:0,type:"warning",bordered:!1,class:"page-alert"},{default:ee(()=>[I(" 无法读取节点数据："+m(i.value),1)]),_:1})):A("",!0),c("section",to,[(x(!0),z(X,null,oe(a.value,r=>(x(),z("article",{key:r.key,class:se(["card stat",`tone-${r.tone}`])},[c("div",no,[c("span",ao,[Y(Ne,{name:r.icon,size:17},null,8,["name"])]),c("span",lo,m(r.label),1)]),c("div",io,m(r.value),1),c("div",co,m(r.hint),1),r.bar>0?(x(),z("div",uo,[c("span",{style:Ee({width:Math.min(100,r.bar)+"%"})},null,4)])):A("",!0)],2))),128))]),c("section",ho,[c("header",po,[t[0]||(t[0]=c("h2",null,"节点",-1)),c("span",go,m(l.value.length)+" 台",1)]),h.value?(x(),z("div",vo,[Y(q(so),{size:"small"}),t[1]||(t[1]=I(" 加载中…"))])):l.value.length===0?(x(),z("div",mo,t[2]||(t[2]=[c("p",null,"还没有节点接入。",-1),c("p",{class:"muted"},"在受管机器上启动 agent，它会主动连到面板并出现在这里：",-1),c("code",{class:"snippet"},"saopanel-agent --server wss://<面板地址>/agent",-1)]))):(x(),z("div",bo,[(x(!0),z(X,null,oe(l.value,r=>(x(),z("div",{key:r.id,class:"node-row"},[c("div",fo,[c("span",{class:se(["dot",{on:r.status==="online"}])},null,2),c("div",null,[c("div",Co,m(r.name),1),c("div",ko,m(r.os)+"/"+m(r.arch)+" · agent "+m(r.agent_version),1)])]),c("div",yo,[c("div",null,[t[3]||(t[3]=c("span",{class:"muted"},"CPU",-1)),I(" "+m(r.snapshot?.cpu.warming_up?"—":v(r.snapshot?.cpu.usage_pct)),1)]),c("div",null,[t[4]||(t[4]=c("span",{class:"muted"},"内存",-1)),I(" "+m(v(r.snapshot?.mem.used_pct)),1)]),c("div",null,[t[5]||(t[5]=c("span",{class:"muted"},"运行",-1)),I(" "+m(f(r.snapshot?.uptime_sec)),1)])]),c("div",xo,[Y(q(Ye),{type:r.status==="online"?"success":"default",size:"small",bordered:!1},{default:ee(()=>[I(m(r.status==="online"?"在线":"离线"),1)]),_:2},1032,["type"]),c("span",zo,m(y(r.last_seen_sec)),1)])]))),128))]))]),c("p",_o,[o.value?(x(),z(X,{key:0},[I(m(o.value.version)+" · "+m(o.value.commit)+" · 数据库 "+m(o.value.db),1)],64)):A("",!0)])]))}});export{Ye as N,Po as _,so as a,Le as u};
