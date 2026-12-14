package affected

import (
	"reflect"
	"testing"
)

const (
	shopRoot     = "github.com/quentinalbertone/goaffected"
	shopAPI      = "github.com/quentinalbertone/goaffected/pkg/api"
	shopInvoice  = "github.com/quentinalbertone/goaffected/pkg/invoice"
	shopOrder    = "github.com/quentinalbertone/goaffected/pkg/order"
	shopCheckout = "github.com/quentinalbertone/goaffected/e2e/checkout"
	shopRefund   = "github.com/quentinalbertone/goaffected/e2e/refund"
)

// The same conditions as this .goaffected.yaml, for the shop of
// shopPackages (patterns already normalized, as config.Load returns them):
//
//	conditions:
//	  e2e: [./e2e/...]                     # start the binary: slow
//	  sandbox: [./e2e/refund]              # calls the payment provider's sandbox
//	  payments: [./e2e/payments]           # typo: no such package
var shopConditions = map[string][]string{
	"e2e":      {"./e2e/..."},
	"sandbox":  {"./e2e/refund"},
	"payments": {"./e2e/payments"},
}

func TestGate(t *testing.T) {
	// go.sum changed: the go.mod trigger selects every package.
	everything := []string{shopRoot, shopAPI, shopInvoice, shopOrder, shopCheckout, shopRefund}

	tests := []struct {
		name        string
		conds       map[string][]string
		with        []string // -with keywords
		affected    []string
		wantKept    []string
		wantDropped []Dropped
	}{
		{
			name:     "no -with: e2e suites left out, each with the keywords it needs",
			conds:    shopConditions,
			affected: everything,
			wantKept: []string{shopRoot, shopAPI, shopInvoice, shopOrder},
			wantDropped: []Dropped{
				{Package: shopCheckout, Missing: []string{"e2e"}},
				{Package: shopRefund, Missing: []string{"e2e", "sandbox"}},
			},
		},
		{
			name:     "-with e2e: checkout runs, refund still needs sandbox",
			conds:    shopConditions,
			with:     []string{"e2e"},
			affected: everything,
			wantKept: []string{shopRoot, shopCheckout, shopAPI, shopInvoice, shopOrder},
			wantDropped: []Dropped{
				{Package: shopRefund, Missing: []string{"sandbox"}},
			},
		},
		{
			name:     "-with sandbox alone: refund still needs e2e",
			conds:    shopConditions,
			with:     []string{"sandbox"},
			affected: everything,
			wantKept: []string{shopRoot, shopAPI, shopInvoice, shopOrder},
			wantDropped: []Dropped{
				{Package: shopCheckout, Missing: []string{"e2e"}},
				{Package: shopRefund, Missing: []string{"e2e"}},
			},
		},
		{
			name:     "-with e2e,sandbox: every affected package",
			conds:    shopConditions,
			with:     []string{"e2e", "sandbox"},
			affected: everything,
			wantKept: []string{shopRoot, shopCheckout, shopRefund, shopAPI, shopInvoice, shopOrder},
		},
		{
			name:     "a keyword never adds a package: order changed, refund isn't affected",
			conds:    shopConditions,
			with:     []string{"e2e", "sandbox"},
			affected: []string{shopRoot, shopAPI, shopOrder, shopCheckout},
			wantKept: []string{shopRoot, shopCheckout, shopAPI, shopOrder},
		},
		{
			name:     "two patterns of one keyword match a package: listed once",
			conds:    map[string][]string{"e2e": {"./e2e/...", "./e2e/refund"}},
			affected: []string{shopOrder, shopRefund},
			wantKept: []string{shopOrder},
			wantDropped: []Dropped{
				{Package: shopRefund, Missing: []string{"e2e"}},
			},
		},
		{
			name:     "no conditions: every affected package, sorted and de-duplicated",
			conds:    nil,
			affected: []string{shopOrder, shopAPI, shopOrder, shopCheckout},
			wantKept: []string{shopCheckout, shopAPI, shopOrder},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Gate(tt.conds, tt.with, repo, shopPackages, tt.affected)
			if !reflect.DeepEqual(got.Kept, tt.wantKept) {
				t.Errorf("kept:\n got  %v\n want %v", got.Kept, tt.wantKept)
			}
			if !reflect.DeepEqual(got.Dropped, tt.wantDropped) {
				t.Errorf("dropped:\n got  %+v\n want %+v", got.Dropped, tt.wantDropped)
			}
		})
	}
}

func TestGateUnknownPatterns(t *testing.T) {
	got := Gate(shopConditions, []string{"e2e", "payments"}, repo, shopPackages, []string{shopOrder})
	want := map[string][]string{"payments": {"./e2e/payments"}}
	if !reflect.DeepEqual(got.Unknown, want) {
		t.Errorf("-with e2e,payments: unknown = %v, want %v", got.Unknown, want)
	}

	// Not enabled: the typo can't change the output. The same goes for e2e
	// packages behind a build tag, invisible without -tags.
	got = Gate(shopConditions, []string{"e2e"}, repo, shopPackages, []string{shopOrder})
	if got.Unknown != nil {
		t.Errorf("-with e2e: unknown = %v, want none (payments is not enabled)", got.Unknown)
	}
}
