// Inspect layout containers, including lists clipped by their surrounding panel.
// Text cells may deliberately ellipsize and log terminals may scroll horizontally.
export function pageOverflow(document) {
 const root=document.documentElement;
 return [{name:'page',client:root.clientWidth,scroll:root.scrollWidth},
  ...[...document.querySelectorAll('main,.runs,.repos,.issues,.lens-tabs')].filter(node=>node.checkVisibility()).map(node=>({name:node.className||node.tagName,client:node.clientWidth,scroll:node.scrollWidth}))
 ].filter(box=>box.scroll>box.client);
}
