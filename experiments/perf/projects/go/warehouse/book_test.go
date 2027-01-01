package warehouse_test

import (
	"maps"
	"math"
	"testing"

	"example.invalid/warehouse/warehouse"
)

func TestTransfers(t *testing.T) {
	book := warehouse.Book{{SKU: "p", Site: "east"}: 10, {SKU: "q", Site: "east"}: 1,
		{SKU: "q", Site: "west"}: math.MaxInt64}
	good := warehouse.Transfer{SKU: "p", From: "east", To: "west", Quantity: 8}
	for _, bad := range []warehouse.Transfer{
		good, {}, {SKU: "q", From: "east", To: "west", Quantity: 1},
	} {
		before := maps.Clone(book)
		if book.Apply([]warehouse.Transfer{good, bad}) == nil || !maps.Equal(book, before) {
			t.Fatalf("non-atomic batch with %+v", bad)
		}
	}
	if err := book.Apply([]warehouse.Transfer{good}); err != nil || book[warehouse.Bin{SKU: "p", Site: "west"}] != 8 {
		t.Fatal("missing transfer", book, err)
	}
}
