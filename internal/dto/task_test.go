package dto

import "testing"

func TestIsSHA(t *testing.T) {
	if !IsSHA("0123456789abcdef0123456789abcdef01234567") || IsSHA("abc") || IsSHA("0123456789ABCDEF0123456789abcdef01234567") {
		t.Fatal("IsSHA wrong")
	}
}
