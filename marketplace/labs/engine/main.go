//go:build !js

package main

import (
	"bufio"
	"context"
	"fmt"
	"os"
)

func main() {
	l := &lab{}
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(nil, 1<<20)
	for in.Scan() {
		a, err := l.serve(context.Background(), in.Text())
		if err != nil {
			fmt.Println("error:", err)
			continue
		}
		fmt.Println(a)
	}
}
