package main

import "testing"

// TestRepositoryCatalogsAreConsistent runs the check of the catalogs as a
// test: the template matches the code and the placeholders and plural forms of
// what is translated are right. No language has to be complete, the
// translations come from the translation service.
func TestRepositoryCatalogsAreConsistent(t *testing.T) {
	if err := check("../..", nil); err != nil {
		t.Fatal(err)
	}
}

func TestSnakeAndFlags(t *testing.T) {
	if got := flagsOf("{a} and %d"); len(got) != 2 {
		t.Fatalf("flags: %v", got)
	}

	if got := flagsOf("100%% sure"); len(got) != 0 {
		t.Fatalf("flags: %v", got)
	}
}
