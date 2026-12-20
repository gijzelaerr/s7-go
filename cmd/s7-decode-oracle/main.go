// Command s7-decode-oracle answers s7-lean's decoder oracle protocol on standard input
// and output, for its conformance corpus (conformance/v1/decode.json):
//
//	python .corpus/integration/conformance.py check-oracle ./s7-decode-oracle
package main

import (
	"bufio"
	"fmt"
	"os"

	"github.com/gijzelaerr/s7-go/internal/oracle"
)

func main() {
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(make([]byte, 1<<20), 1<<26)
	out := bufio.NewWriter(os.Stdout)
	defer out.Flush()
	for in.Scan() {
		fmt.Fprintln(out, oracle.Answer(in.Text()))
		if err := out.Flush(); err != nil {
			os.Exit(1)
		}
	}
}
