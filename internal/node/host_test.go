package node

import "testing"

const procSample = `0.52 0.48 0.40 2/512 1234
262803.12 1000.00
Inter-|   Receive                                                |  Transmit
 face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed
    lo: 999 1 0 0 0 0 0 0 999 1 0 0 0 0 0 0
enp3s0: 1000 10 0 0 0 0 0 0 2000 20 0 0 0 0 0 0
 virbr0: 500 5 0 0 0 0 0 0 500 5 0 0 0 0 0 0
 vnet3: 700 5 0 0 0 0 0 0 700 5 0 0 0 0 0 0
`

func TestParseProcStats(t *testing.T) {
	ps, err := parseProcStats([]byte(procSample))
	if err != nil {
		t.Fatal(err)
	}
	if ps.load != [3]float64{0.52, 0.48, 0.40} {
		t.Errorf("load = %v", ps.load)
	}
	if ps.uptime != 262803.12 {
		t.Errorf("uptime = %v", ps.uptime)
	}
	// Only the physical interface counts; bridges/taps would double count.
	if ps.rx != 1000 || ps.tx != 2000 {
		t.Errorf("rx/tx = %d/%d", ps.rx, ps.tx)
	}
}

func TestJstr(t *testing.T) {
	if got := jstr([]byte(`"hello"`)); got != "hello" {
		t.Error(got)
	}
	if got := jstr([]byte(`[104,105]`)); got != "hi" {
		t.Error(got)
	}
}
