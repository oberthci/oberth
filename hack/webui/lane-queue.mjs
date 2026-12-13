// Workers take whole lanes; failures are joined without cancelling later work.
export async function runLaneQueue(jobs, workers, run) {
 let next=0;
 const outcomes=new Array(jobs.length);
 await Promise.all(Array.from({length:Math.min(workers,jobs.length)},async()=>{
  while(next<jobs.length){
   const index=next++;
   try{outcomes[index]={status:'fulfilled',value:await run(jobs[index])};}
   catch(reason){outcomes[index]={status:'rejected',reason};}
  }
 }));
 return outcomes;
}
