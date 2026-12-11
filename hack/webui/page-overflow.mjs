// Inspect layout containers and every visible horizontal scroller inside main, except log terminals.
export function pageOverflow(document) {
 const root=document.documentElement;
 const containers=[...document.querySelectorAll('main,main *')].filter(node=>node.checkVisibility()&&!node.closest('.terminal')&&
  (node.matches('main,.runs,.repos,.issues,.lens-tabs')||['auto','scroll'].includes(document.defaultView.getComputedStyle(node).overflowX)));
 return [{name:'page',client:root.clientWidth,scroll:root.scrollWidth},
  ...containers.map(node=>({name:node.className||node.tagName,client:node.clientWidth,scroll:node.scrollWidth}))
 ].filter(box=>box.scroll>box.client);
}
