//go:build js

package main

import (
	"context"
	"syscall/js"
)

// main gives the page yanetesLab(request): JSON in, a promise of JSON out.
// Requests are answered one after another.
func main() {
	type call struct {
		body            string
		resolve, reject js.Value
	}
	calls := make(chan call, 64)
	js.Global().Set("yanetesLab", js.FuncOf(func(_ js.Value, args []js.Value) any {
		body := args[0].String()
		var executor js.Func
		executor = js.FuncOf(func(_ js.Value, handlers []js.Value) any {
			calls <- call{body, handlers[0], handlers[1]}
			return nil
		})
		defer executor.Release()
		return js.Global().Get("Promise").New(executor)
	}))
	js.Global().Call("dispatchEvent", js.Global().Get("Event").New("yanetes-lab-ready"))
	l := &lab{}
	for c := range calls {
		a, err := l.serve(context.Background(), c.body)
		if err != nil {
			c.reject.Invoke(js.Global().Get("Error").New(err.Error()))
			continue
		}
		c.resolve.Invoke(a)
	}
}
