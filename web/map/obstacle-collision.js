const indices=new WeakMap();
const LEAF_SIZE=8;
const MAX_CONTACT_EDGES=8;
const bounds=(ax,ay,bx,by)=>[Math.min(ax,bx),Math.min(ay,by),Math.max(ax,bx),Math.max(ay,by)];
const overlaps=(a,b)=>a[0]<=b[2]&&b[0]<=a[2]&&a[1]<=b[3]&&b[1]<=a[3];
const pointKey=(x,y)=>`${x}:${y}`;

function build(edges){
 const joins=new Map();
 const entries=edges.map(coordinates=>{
  const [ax,ay,bx,by]=coordinates;
  const edge={coordinates,a:{x:ax,y:ay},b:{x:bx,y:by},bounds:bounds(...coordinates)};
  for(const key of [pointKey(ax,ay),pointKey(bx,by)]){
   if(!joins.has(key))joins.set(key,[]);
   joins.get(key).push(edge);
  }
  return edge;
 });
 function branch(items){
  const [left,top,right,bottom]=items.reduce((b,e)=>[
   Math.min(b[0],e.bounds[0]),Math.min(b[1],e.bounds[1]),Math.max(b[2],e.bounds[2]),Math.max(b[3],e.bounds[3])
  ],items[0].bounds);
  const node={bounds:[left,top,right,bottom]};
  if(items.length<=LEAF_SIZE){node.items=items;return node;}
  const axis=bottom-top>right-left?1:0;
  items.sort((a,b)=>(a.coordinates[axis]+a.coordinates[axis+2])-(b.coordinates[axis]+b.coordinates[axis+2]));
  const middle=items.length>>1;
  node.left=branch(items.slice(0,middle));
  node.right=branch(items.slice(middle));
  return node;
 }
 return {root:branch(entries),joins};
}

function determinant(x,y,dx,dy){
 const a=x*dy,b=y*dx,d=a-b;
 return Math.abs(d)<=4*Number.EPSILON*(Math.abs(a)+Math.abs(b))?0:d;
}

export function obstacleIntersectionParameter([ax,ay,bx,by],from,to){
 const sx=bx-ax,sy=by-ay;
 const p=determinant(sx,sy,from.x-ax,from.y-ay),q=determinant(sx,sy,to.x-ax,to.y-ay);
 if(p===0||(p>0&&q>0)||(p<0&&q<0))return null;
 const rx=to.x-from.x,ry=to.y-from.y;
 const a=determinant(rx,ry,ax-from.x,ay-from.y),b=determinant(rx,ry,bx-from.x,by-from.y);
 return Math.min(a,b)<=0&&Math.max(a,b)>=0?p/(p-q):null;
}

export function obstacleContact(edges,from,to){
 if(!edges?.length)return null;
 let index=indices.get(edges);
 if(!index){index=build(edges);indices.set(edges,index);}
 const path=bounds(from.x,from.y,to.x,to.y);
 let parameter=Infinity,hit=[];
 function visit(node){
  if(!overlaps(node.bounds,path))return;
  if(!node.items){visit(node.left);visit(node.right);return;}
  for(const edge of node.items){
   if(!overlaps(edge.bounds,path))continue;
   const [ax,ay,bx,by,side=0]=edge.coordinates;
   if(side===2||side&&Math.sign(determinant(bx-ax,by-ay,from.x-ax,from.y-ay))!==side)continue;
   const t=obstacleIntersectionParameter(edge.coordinates,from,to);
   if(t===null||t>parameter)continue;
   if(t<parameter){parameter=t;hit=[];}
   if(hit.length<MAX_CONTACT_EDGES)hit.push(edge);
  }
 }
 visit(index.root);
 return hit.length?{parameter,edges:hit}:null;
}

// Unlike collision contact, a spatial-effect trace needs every crossed edge,
// including coincident edges and the shared endpoint of split walls.
export function obstacleIntersections(edges,from,to){
 if(!edges?.length)return [];
 let index=indices.get(edges);
 if(!index){index=build(edges);indices.set(edges,index);}
 const path=bounds(from.x,from.y,to.x,to.y),hits=[];
 function visit(node){
  if(!overlaps(node.bounds,path))return;
  if(!node.items){visit(node.left);visit(node.right);return;}
  for(const edge of node.items){
   if(!overlaps(edge.bounds,path))continue;
   const [ax,ay,bx,by,side=0]=edge.coordinates;
   if(side&&Math.sign(determinant(bx-ax,by-ay,from.x-ax,from.y-ay))!==side)continue;
   if(obstacleIntersectionParameter(edge.coordinates,from,to)!==null)hits.push(edge.coordinates);
  }
 }
 visit(index.root);return hits;
}

export function adjacentObstacles(edges,point){
 return indices.get(edges)?.joins.get(pointKey(point.x,point.y))||[];
}
