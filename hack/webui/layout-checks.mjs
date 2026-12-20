export function inlineFontDraw(rows,read) {
 const changed=[];
 for(const row of rows)for(const node of row.querySelectorAll('*')) {
  const style=getComputedStyle(node),parent=getComputedStyle(node.parentElement);
  if(style.display.startsWith('inline')&&node.checkVisibility()&&(style.fontFamily!==parent.fontFamily||style.fontSize!==parent.fontSize))changed.push([node,node.style.fontSize,parseFloat(style.fontSize)]);
 }
 const normal=read();
 try {
  for(const [node,,size] of changed)node.style.fontSize=size*1.5+'px';
  return {normal,enlarged:read()};
 } finally {for(const [node,size] of changed)node.style.fontSize=size;}
}
