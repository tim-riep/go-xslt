package xpath

import "fmt"

func init() {
	coreFuncs["load-xquery-module"] = fnLoadXQueryModule
}

// fnLoadXQueryModule is fn:load-xquery-module where no XQuery processor is
// available, which F&O 3.1 §16.3.1 gives an error of its own.
func fnLoadXQueryModule(_ *Context, a []Object) (Object, error) {
	if ToString(a[0]) == "" {
		return nil, fmt.Errorf("err:FOQM0001: fn:load-xquery-module needs a module URI")
	}
	return nil, fmt.Errorf("err:FOQM0006: fn:load-xquery-module: no XQuery processor is available")
}
