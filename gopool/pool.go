// Copyright 2016 [errgroup.Group] The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.
package gopool

import "fmt"

func All(fns ...func() (e error)) (e error) {
	return AllWithLimit(-1, fns...)
}

func AllWithLimit(max int, fns ...func() (e error)) (e error) {
	var g Group
	g.SetLimit(max)
	for _, v := range fns {
		g.Go(v)
	}
	return g.Wait()
}

// Go will be replace your custom async go
var Go = func(fn func()) {
	go func() {
		defer func() {
			if i := recover(); i != nil {
				fmt.Printf("gopool.Go panic recover %v\n", i)
			}
		}()
		fn()
	}()
}
