package repo

import (
	"fmt"

	"github.com/jinzhu/copier"
)

// to copies the same-named fields of an ent row into a new dto value.
func to[T any](src any) *T {
	dst := new(T)
	if err := copier.Copy(dst, src); err != nil {
		panic(fmt.Sprintf("convert %T: %v", src, err)) // only fails on mismatched types, a programming error
	}
	return dst
}

// toAll converts a list of ent rows.
func toAll[T, S any](src []S) []*T {
	out := make([]*T, len(src))
	for i, s := range src {
		out[i] = to[T](s)
	}
	return out
}
