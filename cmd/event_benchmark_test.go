package cmd

import (
	"fmt"
	"io"
	"testing"
)

func BenchmarkEventNotificationTable(b *testing.B) {
	headers := []string{"NOTIFICATION ID", "OBJECT", "EVENT", "RECORD ID", "SUBSCRIPTION", "STATUS", "EVENT TIME"}
	for _, count := range []int{20, 100} {
		b.Run(fmt.Sprint(count), func(b *testing.B) {
			rows := make([][]string, count)
			for i := range rows {
				rows[i] = []string{
					fmt.Sprintf("00000000-1111-2222-3333-%012d", i), "customer", "Updated",
					fmt.Sprint(864691128455135200 + i), "巡店提醒", "SUCCESS", "2026-12-04T11:11:15.276Z",
				}
			}
			b.ReportAllocs()
			for b.Loop() {
				if err := writeEventList(io.Discard, "event notifications", int64(count), headers, rows); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
