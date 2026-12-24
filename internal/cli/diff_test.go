package cli

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestUnifiedDiff(t *testing.T) {
	assert.Empty(t, unifiedDiff("a.pkl", "x\n", "x\n"))

	a := "one\ntwo  \nthree\nfour\nfive\nsix\nseven\neight\nnine\nten\n\n\n\neleven"
	b := formatPkl(a)
	d := unifiedDiff("a.pkl", a, b)
	assert.Equal(t, `--- a.pkl
+++ a.pkl (formatted)
@@ -1,5 +1,5 @@
 one
-two  ⏎
+two
 three
 four
 five
@@ -9,6 +9,4 @@
 nine
 ten
 
-
-
-eleven\ No newline at end of file
+eleven
`, d)
	// Two changes close together share one hunk.
	d = unifiedDiff("b.pkl", "a \nb\nc \n", "a\nb\nc\n")
	assert.Equal(t, 1, strings.Count(d, "@@ -"))
}
