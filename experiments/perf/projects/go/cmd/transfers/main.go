package main

import (
	"encoding/json"
	"fmt"
	"os"

	"example.invalid/warehouse/warehouse"
)

func main() {
	var batch []warehouse.Transfer
	if err := json.NewDecoder(os.Stdin).Decode(&batch); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	book := warehouse.Book{{SKU: "p", Site: "east"}: 10}
	if err := book.Apply(batch); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println(book[warehouse.Bin{SKU: "p", Site: "east"}])
}
