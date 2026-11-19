package repo

import (
	"fmt"

	"github.com/jinzhu/copier"
)

// to copies the same-named fields of an ent row into a new dto value.
func to[T any](src any) (*T, error) {
	dst := new(T)
	if err := copier.Copy(dst, src); err != nil {
		return nil, fmt.Errorf("convert %T to %T: %w", src, dst, err)
	}
	return dst, nil
}

// toAll converts a list of ent rows; err is the query error, passed through so callers can return in one line.
func toAll[T, S any](src []S, err error) ([]*T, error) {
	if err != nil {
		return nil, err
	}
	out := make([]*T, len(src))
	for i, s := range src {
		if out[i], err = to[T](s); err != nil {
			return nil, err
		}
	}
	return out, nil
}
