package main
import (
 "testing"
 v685 "github.com/shawtymarco/go-multiversion/data/v685"
 "bedrock-cross-version-relay/internal/blocktranslate"
)
func TestPrintFurnaceID(t *testing.T){
 st,err:=v685.BlockStates(); if err!=nil {t.Fatal(err)}
 m,err:=blocktranslate.New(685,2225,true,nil); if err!=nil {t.Fatal(err)}
 for _,s:=range st {
  if s.Name=="minecraft:furnace" {
   id,ok:=m.SourceID(s.Name,s.Properties)
   t.Logf("furnace props=%v hashedID=%d ok=%v",s.Properties,id,ok)
   return
  }
 }
 t.Log("no furnace state")
}
