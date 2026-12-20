package openwrt

import (
	"bytes"
	"fmt"
	"testing"
)

// 模拟 nlbw -g mac 的六列输出. 构造数据和运行外部命令的开销与解析分开计算.
func benchmarkNLBW(b *testing.B, parse func([]byte) error) {
	for _, n := range []int{30, 100, 1000, 10000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			var buf bytes.Buffer
			buf.WriteString(`{"columns":["mac","conns","rx_bytes","rx_pkts","tx_bytes","tx_pkts"],"data":[`)
			for i := range n {
				if i != 0 {
					buf.WriteByte(',')
				}
				fmt.Fprintf(&buf, `["02:11:22:33:%02x:%02x",42,1234567890,987654,987654321,123456]`, i>>8, i&255)
			}
			buf.WriteString("]}")
			data := buf.Bytes()
			b.SetBytes(int64(len(data)))
			b.ReportAllocs()
			for b.Loop() {
				if err := parse(data); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkParseNLBW(b *testing.B) {
	benchmarkNLBW(b, func(data []byte) error {
		_, err := parseNLBW(data)
		return err
	})
}

func BenchmarkParseNLBWDevice(b *testing.B) {
	benchmarkNLBW(b, func(data []byte) error {
		_, _, err := parseNLBWDevice(data, "02:11:22:33:00:01")
		return err
	})
}
