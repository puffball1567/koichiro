package main

import (
	"github.com/puffball1567/koichiro/internal/asm"
	"github.com/puffball1567/koichiro/internal/asm/x86/table"
)

func init() { tables[asm.X8664] = source{table.New, table.Samples} }
