package xslt

import (
	"reflect"
	"testing"
)

// TestSwitchedInstructionsAreNotExecers pins execInstrRaw's dispatch order: the
// concrete-type switch comes before the execer interface check, which is
// equivalent only while no instruction type the switch names implements
// execer. The list is the switch's cases; a type added to the switch is added
// here.
func TestSwitchedInstructionsAreNotExecers(t *testing.T) {
	execerType := reflect.TypeOf((*execer)(nil)).Elem()
	for _, in := range []instruction{&analyzeString{}, &applyTemplates{}, &attrInstr{}, &callTemplate{}, &chooseInstr{}, &commentInstr{}, &copyInstr{}, &copyOf{}, &elemInstr{}, &forEach{}, &ifInstr{}, &litElement{}, &litText{}, &localVar{}, &piInstr{}, &sequenceInstr{}, &textInstr{}, &valueOf{}} {
		if reflect.TypeOf(in).Implements(execerType) {
			t.Errorf("%T implements execer but is dispatched by execInstrRaw's type switch", in)
		}
	}
}
