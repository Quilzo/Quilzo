package feature
import ("testing";"os";"strings";"slices")
func TestZZUnseen(t *testing.T){
 b,_:=os.ReadFile(os.Getenv("UNSEEN")); tot,sure1,first,among,wrongSure,none:=0,0,0,0,0,0
 for _,l:=range strings.Split(strings.TrimSpace(string(b)),"\n"){ want,said,_:=strings.Cut(l,"|"); tot++
  near,sure:=NearKinds(said); var n []string; for _,k:=range near{n=append(n,k.Name)}
  if sure&&n[0]==want{sure1++}; if len(n)>0&&n[0]==want{first++}; if slices.Contains(n,want){among++} else {
   if sure{wrongSure++; t.Logf("WRONG SURE %q want %s got %v",said,want,n)} else if len(n)==0{none++; t.Logf("none %q want %s",said,want)} else {t.Logf("not among %q want %s got %v",said,want,n)}}
  if len(n)>0&&n[0]!=want&&slices.Contains(n,want){t.Logf("   later %q want %s got %v",said,want,n)}
 }
 t.Logf("total %d sure-right %d first %d among %d wrong-sure %d none %d",tot,sure1,first,among,wrongSure,none)
}
