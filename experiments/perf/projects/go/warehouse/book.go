// Package warehouse tracks quantities at several fulfillment sites.
package warehouse

import (
	"errors"
	"math"
)

type Bin struct {
	SKU, Site string
}

type Transfer struct {
	SKU, From, To string
	Quantity      int64
}

type Book map[Bin]int64

// Apply refuses the entire batch if any one transfer fails.
func (b Book) Apply(batch []Transfer) error {
	staged := make(Book)
	get := func(bin Bin) int64 {
		if n, ok := staged[bin]; ok {
			return n
		}
		return b[bin]
	}
	for _, t := range batch {
		src, dst := Bin{t.SKU, t.From}, Bin{t.SKU, t.To}
		if t.SKU == "" || t.From == "" || t.To == "" || src == dst || t.Quantity <= 0 {
			return errors.New("invalid transfer")
		}
		if get(src) < t.Quantity || get(dst) > math.MaxInt64-t.Quantity {
			return errors.New("out of range")
		}
		staged[src] = get(src) - t.Quantity
		staged[dst] = get(dst) + t.Quantity
	}
	for bin, qty := range staged {
		b[bin] = qty
	}
	return nil
}
