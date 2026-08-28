package main

import (
	"fmt"
	"os"

	"atomicgo.dev/assert"
)

func main() {
	if !assert.Equal(1, 1) || !assert.Contains([]int{1, 2, 3}, 2) {
		fmt.Println("buildtest: atomicgo.dev/assert misbehaved")
		os.Exit(1)
	}

	fmt.Println("buildtest: atomicgo.dev/assert works")
}
