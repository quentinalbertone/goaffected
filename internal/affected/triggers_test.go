package affected

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/quentinalbertone/goaffected/internal/config"
	"github.com/quentinalbertone/goaffected/internal/golist"
)

// A web shop: the order logic, its HTTP API, invoices rendered from
// templates read at runtime (not embedded), and e2e test suites.
var shopPackages = []golist.Package{
	{ImportPath: "github.com/quentinalbertone/goaffected", Dir: repo},
	{ImportPath: "github.com/quentinalbertone/goaffected/pkg/api", Dir: repo + "/pkg/api"},
	{ImportPath: "github.com/quentinalbertone/goaffected/pkg/invoice", Dir: repo + "/pkg/invoice"},
	{ImportPath: "github.com/quentinalbertone/goaffected/pkg/order", Dir: repo + "/pkg/order"},
	{ImportPath: "github.com/quentinalbertone/goaffected/e2e/checkout", Dir: repo + "/e2e/checkout"},
	{ImportPath: "github.com/quentinalbertone/goaffected/e2e/refund", Dir: repo + "/e2e/refund"},
}

// The same triggers as this .goaffected.yaml (paths already normalized, as
// config.Load returns them):
//
//	triggers:
//	  - files: [go.mod, go.sum]                # 0
//	    test: all
//	  - files: [pkg/order/]                    # 1
//	    test: [./e2e/checkout]
//	  - files: [e2e/checkout/]                 # 2
//	    test: [./pkg/order]
//	  - files: [deploy/templates/]             # 3
//	    test: [./pkg/invoice, ./e2e/...]
//	  - files: [pkg/api/openapi.yaml]          # 4
//	    test: [./e2e/payments]                 # typo: no such package
var shopTriggers = []config.Trigger{
	{Files: []string{"go.mod", "go.sum"}, Test: config.Targets{All: true}},
	{Files: []string{"pkg/order"}, Test: config.Targets{Patterns: []string{"./e2e/checkout"}}},
	{Files: []string{"e2e/checkout"}, Test: config.Targets{Patterns: []string{"./pkg/order"}}},
	{Files: []string{"deploy/templates"}, Test: config.Targets{Patterns: []string{"./pkg/invoice", "./e2e/..."}}},
	{Files: []string{"pkg/api/openapi.yaml"}, Test: config.Targets{Patterns: []string{"./e2e/payments"}}},
}

func TestApplyTriggers(t *testing.T) {
	tests := []struct {
		name    string
		changed []string // relative to the repo root
		want    []Fired
	}{
		{
			name:    "go.sum changed: every package",
			changed: []string{"go.sum"},
			want: []Fired{{
				Index: 0,
				Files: []string{"go.sum"},
				Packages: []string{
					"github.com/quentinalbertone/goaffected",
					"github.com/quentinalbertone/goaffected/e2e/checkout",
					"github.com/quentinalbertone/goaffected/e2e/refund",
					"github.com/quentinalbertone/goaffected/pkg/api",
					"github.com/quentinalbertone/goaffected/pkg/invoice",
					"github.com/quentinalbertone/goaffected/pkg/order",
				},
			}},
		},
		{
			name:    "file under a directory entry: order changed, run the checkout e2e tests",
			changed: []string{"pkg/order/discount.go"},
			want: []Fired{{
				Index:    1,
				Files:    []string{"pkg/order/discount.go"},
				Packages: []string{"github.com/quentinalbertone/goaffected/e2e/checkout"},
			}},
		},
		{
			name:    "the other direction: checkout e2e changed, re-test order",
			changed: []string{"e2e/checkout/testdata/cart.json"},
			want: []Fired{{
				Index:    2,
				Files:    []string{"e2e/checkout/testdata/cart.json"},
				Packages: []string{"github.com/quentinalbertone/goaffected/pkg/order"},
			}},
		},
		{
			name:    "/... pattern: a template changed, invoice and every e2e suite",
			changed: []string{"deploy/templates/invoice.html.tmpl"},
			want: []Fired{{
				Index: 3,
				Files: []string{"deploy/templates/invoice.html.tmpl"},
				Packages: []string{
					"github.com/quentinalbertone/goaffected/e2e/checkout",
					"github.com/quentinalbertone/goaffected/e2e/refund",
					"github.com/quentinalbertone/goaffected/pkg/invoice",
				},
			}},
		},
		{
			name:    "pattern matching no package is reported, not silently dropped",
			changed: []string{"pkg/api/openapi.yaml"},
			want: []Fired{{
				Index:   4,
				Files:   []string{"pkg/api/openapi.yaml"},
				Unknown: []string{"./e2e/payments"},
			}},
		},
		{
			name:    "several triggers fire for one change set",
			changed: []string{"pkg/order/order.go", "e2e/checkout/checkout_test.go", "README.md"},
			want: []Fired{
				{Index: 1, Files: []string{"pkg/order/order.go"}, Packages: []string{"github.com/quentinalbertone/goaffected/e2e/checkout"}},
				{Index: 2, Files: []string{"e2e/checkout/checkout_test.go"}, Packages: []string{"github.com/quentinalbertone/goaffected/pkg/order"}},
			},
		},
		{
			name:    "a directory entry doesn't match a sibling with the same prefix",
			changed: []string{"pkg/orderbook/book.go"},
			want:    nil,
		},
		{
			name:    "no trigger matches",
			changed: []string{"pkg/api/handler.go", "docs/usage.md"},
			want:    nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var files []string
			for _, f := range tt.changed {
				files = append(files, repo+"/"+f)
			}
			got := ApplyTriggers(shopTriggers, repo, repo, files, shopPackages)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("fired:\n got  %s\n want %s", formatFired(got), formatFired(tt.want))
			}
		})
	}
}

func formatFired(fired []Fired) string {
	var b strings.Builder
	for _, f := range fired {
		fmt.Fprintf(&b, "\n   triggers[%d] files=%v packages=%v unknown=%v", f.Index, f.Files, f.Packages, f.Unknown)
	}
	return b.String()
}
