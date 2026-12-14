package main

import (
	"bytes"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/quentinalbertone/goaffected/internal/testrepo"
)

// A small web shop. Arrows are imports:
//
//	cmd/shop → pkg/api → pkg/order → pkg/money
//	                     pkg/invoice → pkg/money
//
// e2e/checkout tests the shop by running its binary: it imports nothing from
// the shop, so only the triggers in .goaffected.yaml link it to pkg/order.
// It is slow, so a condition prints it only with -with e2e.
var shopFiles = map[string]string{
	"go.mod": "module " + testModule + "\n\ngo 1.22\n",
	".goaffected.yaml": `triggers:
  - files: [go.mod, go.sum]        # dependency change: test everything
    test: all
  - files: [pkg/order/]            # order changed: run the checkout e2e suite
    test: [./e2e/checkout]
  - files: [e2e/checkout/]         # e2e changed: re-test order
    test: [./pkg/order]
conditions:
  e2e: [./e2e/...]                 # slow: only with -with e2e
`,
	"pkg/money/money.go": `// Package money handles amounts in euro cents.
package money

import "fmt"

type Cents int64

func (c Cents) String() string { return fmt.Sprintf("%d.%02d EUR", c/100, c%100) }
`,
	"pkg/order/order.go": `package order

import "` + testModule + `/pkg/money"

type Line struct {
	SKU   string
	Qty   int
	Price money.Cents
}

type Order struct{ Lines []Line }

func (o Order) Total() money.Cents {
	var total money.Cents
	for _, l := range o.Lines {
		total += money.Cents(l.Qty) * l.Price
	}
	return total
}
`,
	"pkg/order/order_test.go": `package order

import "testing"

func TestTotal(t *testing.T) {
	o := Order{Lines: []Line{{SKU: "MUG-01", Qty: 2, Price: 1250}}}
	if got := o.Total().String(); got != "25.00 EUR" {
		t.Errorf("Total() = %s", got)
	}
}
`,
	"pkg/order/testdata/discounts.json": `{"WELCOME10": 10}` + "\n",
	"pkg/api/api.go": `package api

import (
	"fmt"
	"net/http"

	"` + testModule + `/pkg/order"
)

func CartTotal(o order.Order) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { fmt.Fprintln(w, o.Total()) }
}
`,
	"pkg/invoice/invoice.go": `package invoice

import (
	"fmt"

	"` + testModule + `/pkg/money"
)

func Line(desc string, amount money.Cents) string { return fmt.Sprintf("%-30s %s", desc, amount) }
`,
	"cmd/shop/main.go": `package main

import (
	"net/http"

	"` + testModule + `/pkg/api"
	"` + testModule + `/pkg/order"
)

func main() { http.ListenAndServe(":8080", api.CartTotal(order.Order{})) }
`,
	"e2e/checkout/checkout_test.go": `// Package checkout runs the shop binary end to end.
package checkout

import "testing"

func TestCheckout(t *testing.T) { t.Log("start cmd/shop, add MUG-01 to the cart, pay") }
`,
}

// shopOutput builds the expected stdout from package directories.
func shopOutput(dirs ...string) string {
	var pkgs []string
	for _, d := range dirs {
		pkgs = append(pkgs, testModule+"/"+d)
	}
	return output(pkgs...)
}

// TestIntegration runs the goaffected binary the way a user does, on a shop
// repository with a real history:
//
//	main:     initial ── "invoice: show VAT"   (pushed by someone else after the branch point)
//	           \
//	feature:    one commit per test case       (HEAD)
//
// goaffected -base main must report the feature commit only, never the
// invoice change, and its output must be accepted by go test.
func TestIntegration(t *testing.T) {
	if testing.Short() {
		t.Skip("builds goaffected and runs go test in a temp repo")
	}
	t.Setenv("GOWORK", "off")
	bin := buildGoaffected(t)

	root := testrepo.New(t, shopFiles)
	branchPoint := testrepo.Git(t, root, "rev-parse", "HEAD")
	testrepo.Write(t, root, map[string]string{
		"pkg/invoice/invoice.go": shopFiles["pkg/invoice/invoice.go"] +
			"\nfunc WithVAT(amount money.Cents) money.Cents { return amount * 120 / 100 }\n",
	})
	testrepo.Commit(t, root, "invoice: show VAT")

	tests := []struct {
		name    string
		changes map[string]string // committed on feature
		args    []string          // after -C <root> -base main
		want    string
	}{
		{
			name: "no commit on feature: main's invoice change is not reported",
			want: "",
		},
		{
			name: "order changed: importers (api, cmd/shop) + checkout e2e (trigger, -with e2e)",
			changes: map[string]string{
				"pkg/order/order.go": shopFiles["pkg/order/order.go"] +
					"\nfunc (o Order) Empty() bool { return len(o.Lines) == 0 }\n",
			},
			args: []string{"-with", "e2e"},
			want: shopOutput("cmd/shop", "e2e/checkout", "pkg/api", "pkg/order"),
		},
		{
			name: "order changed, no -with: checkout e2e is left out",
			changes: map[string]string{
				"pkg/order/order.go": shopFiles["pkg/order/order.go"] +
					"\nfunc (o Order) Empty() bool { return len(o.Lines) == 0 }\n",
			},
			want: shopOutput("cmd/shop", "pkg/api", "pkg/order"),
		},
		{
			name: "order test data changed: order alone (api and cmd/shop don't see testdata) + checkout e2e (trigger, -with e2e)",
			changes: map[string]string{
				"pkg/order/testdata/discounts.json": `{"WELCOME10": 10, "SUMMER15": 15}` + "\n",
			},
			args: []string{"-with", "e2e"},
			want: shopOutput("e2e/checkout", "pkg/order"),
		},
		{
			name: "order test changed: order alone + checkout e2e (trigger, -with e2e)",
			changes: map[string]string{
				"pkg/order/order_test.go": shopFiles["pkg/order/order_test.go"] +
					"\nfunc TestEmptyTotal(t *testing.T) {\n\tif got := (Order{}).Total(); got != 0 {\n\t\tt.Errorf(\"Total() = %s\", got)\n\t}\n}\n",
			},
			args: []string{"-with", "e2e"},
			want: shopOutput("e2e/checkout", "pkg/order"),
		},
		{
			name: "checkout e2e changed: trigger re-tests order, not its importers (one hop, -with e2e)",
			changes: map[string]string{
				"e2e/checkout/checkout_test.go": shopFiles["e2e/checkout/checkout_test.go"] +
					"\nfunc TestCheckoutEmptyCart(t *testing.T) { t.Log(\"pay with an empty cart: 400\") }\n",
			},
			args: []string{"-with", "e2e"},
			want: shopOutput("e2e/checkout", "pkg/order"),
		},
		{
			name: "money changed: every importer, but not checkout e2e (pkg/money/ isn't in the trigger)",
			changes: map[string]string{
				"pkg/money/money.go": shopFiles["pkg/money/money.go"] +
					"\nfunc (c Cents) Euros() float64 { return float64(c) / 100 }\n",
			},
			want: shopOutput("cmd/shop", "pkg/api", "pkg/invoice", "pkg/money", "pkg/order"),
		},
		{
			name:    "go.mod changed: every package (trigger, -with e2e)",
			changes: map[string]string{"go.mod": "module " + testModule + "\n\ngo 1.23\n"},
			args:    []string{"-with", "e2e"},
			want:    shopOutput("cmd/shop", "e2e/checkout", "pkg/api", "pkg/invoice", "pkg/money", "pkg/order"),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testrepo.Git(t, root, "switch", "-q", "-C", "feature", branchPoint)
			if tt.changes != nil {
				testrepo.Write(t, root, tt.changes)
				testrepo.Commit(t, root, tt.name)
			}

			stdout, stderr, code := runGoaffected(t, bin, append([]string{"-C", root, "-base", "main"}, tt.args...)...)
			if code != 0 {
				t.Fatalf("exit code %d\nstderr:\n%s", code, stderr)
			}
			if stdout != tt.want {
				t.Errorf("stdout:\n%s\nwant:\n%s", stdout, tt.want)
			}
			if stderr != "" {
				t.Errorf("unexpected warnings:\n%s", stderr)
			}

			// The documented usage: go test $(goaffected).
			if stdout == "" {
				return
			}
			goTest := exec.Command("go", append([]string{"test"}, strings.Fields(stdout)...)...)
			goTest.Dir = root
			if out, err := goTest.CombinedOutput(); err != nil {
				t.Errorf("go test on goaffected's output: %v\n%s", err, out)
			}
		})
	}

	errorTests := []struct {
		name       string
		args       []string
		wantCode   int
		wantStderr string
	}{
		{
			name:       "base that doesn't exist: exit 1",
			args:       []string{"-C", root, "-base", "release/2.0"},
			wantCode:   1,
			wantStderr: "goaffected: listing changed files:",
		},
		{
			name:       "not a git repository: exit 1",
			args:       []string{"-C", t.TempDir()},
			wantCode:   1,
			wantStderr: "goaffected: ",
		},
		{
			name:       "unknown flag: exit 2 with the usage",
			args:       []string{"-C", root, "-since", "main"},
			wantCode:   2,
			wantStderr: "Usage: goaffected",
		},
		{
			name:       "-with keyword not in the config: exit 2",
			args:       []string{"-C", root, "-with", "e2e,slwo"},
			wantCode:   2,
			wantStderr: `-with: unknown keyword "slwo"`,
		},
	}
	for _, tt := range errorTests {
		t.Run(tt.name, func(t *testing.T) {
			stdout, stderr, code := runGoaffected(t, bin, tt.args...)
			if code != tt.wantCode {
				t.Errorf("exit code = %d, want %d\nstderr:\n%s", code, tt.wantCode, stderr)
			}
			if !strings.Contains(stderr, tt.wantStderr) {
				t.Errorf("stderr should contain %q, got:\n%s", tt.wantStderr, stderr)
			}
			if stdout != "" {
				t.Errorf("stdout must stay empty on error (it feeds go test), got %q", stdout)
			}
		})
	}
}

// buildGoaffected compiles this module's binary into a temp dir.
func buildGoaffected(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "goaffected")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return bin
}

// runGoaffected runs the binary and returns its stdout, stderr and exit code.
func runGoaffected(t *testing.T, bin string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	var out, errOut bytes.Buffer
	cmd := exec.Command(bin, args...)
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit):
		code = exit.ExitCode()
	case err != nil:
		t.Fatalf("running goaffected: %v", err)
	}
	return out.String(), errOut.String(), code
}
