package store

import (
 "fmt"
 "os"
 "path/filepath"
 "strings"
 "testing"
 "time"

 "github.com/oberthci/oberth/internal/model"
 "github.com/oberthci/oberth/internal/stateport"
)

func TestDesignAPIMeasure(t *testing.T) {
 ctx := t.Context()
 path := filepath.Join(t.TempDir(), "state.sqlite")
 s, err := Create(ctx, path, testOptions())
 requireOK(t, err)
 tx, err := s.writer.BeginTx(ctx, nil)
 requireOK(t, err)
 exec := func(q string, args ...any) { _, e := tx.ExecContext(ctx, q, args...); requireOK(t,e) }
 exec(`INSERT INTO upstreams(name,org,kind,base_url,key_name) VALUES('origin','team','git','https://oberth.ci','source')`)
 for i := 1; i <= 32; i++ {
  name := fmt.Sprintf("team/repo%d", i)
  if i == 1 { name = "team/repo" }
  exec(`INSERT INTO repositories(id,upstream,name,canonical) VALUES(?,'origin',?,?)`, i, name, "origin/"+name)
 }
 now := s.options.Clock()
 admission := `{"workflow":{"metadata":{"annotations":{"payload":"` + strings.Repeat("x", 300000) + `"}}},"plan":{"exact":true,"entries":[{"path":"build","name":"build"}]}}`
 for i:=1; i<=860; i++ { seedServerRun(exec, i, now, admission) }
 for id:=int64(1); id<=2100; id++ {
  v := listTimeIssue(id, now)
  exec(`INSERT INTO issues(id,revision,upstream,repo,state,value) VALUES(?,1,?,?,?,?)`,id,v.Upstream,v.Repo,v.State,encode(v))
 }
 seedFixtureMemberships(t, tx)
 requireOK(t,tx.Commit())
 requireOK(t,s.Close())
 fi,err:=os.Stat(path)
 requireOK(t,err)
 t.Logf("fixture bytes=%d issues=2100 runs=860",fi.Size())
 scope:=stateport.IssueScope{Upstreams:[]string{"origin"}}
 reads:=[]struct{name string; read func(*Store)error}{
  {"issue/open",func(s *Store)error{_,e:=s.ScopedIssues(ctx,scope,model.IssueFilter{State:"open",Limit:50,Workspace:true});return e}},
  {"issue/closed",func(s *Store)error{_,e:=s.ScopedIssues(ctx,scope,model.IssueFilter{View:"closed",Limit:50});return e}},
  {"issue/metadata-query",func(s *Store)error{_,e:=s.ScopedIssues(ctx,scope,model.IssueFilter{Query:"Invented",State:"open",Limit:50});return e}},
  {"issue/body-query",func(s *Store)error{_,e:=s.ScopedIssues(ctx,scope,model.IssueFilter{Query:"description",State:"open",Limit:50});return e}},
  {"run/all",func(s *Store)error{_,e:=s.ReadRunList(ctx,stateport.RunListFilter{RunFilter:stateport.RunFilter{Limit:50}},func(stateport.Run)bool{return false});return e}},
 }
 for _,r:=range reads{
  var elapsed []time.Duration
  for range 3 {
   s,e:=Open(ctx,path,testOptions())
   requireOK(t,e)
   start:=time.Now()
   requireOK(t,r.read(s))
   elapsed=append(elapsed,time.Since(start))
   start=time.Now()
   requireOK(t,r.read(s))
   elapsed=append(elapsed,time.Since(start))
   requireOK(t,s.Close())
  }
  t.Logf("%s first/warm pairs %v",r.name,elapsed)
 }
}
