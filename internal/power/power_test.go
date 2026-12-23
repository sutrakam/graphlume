package power

import "testing"

func TestConstrained(t *testing.T) {
	for _, tc := range []struct {
		name string
		st   Status
		want bool
	}{
		{"mains", Status{Percent: 5}, false},
		{"battery high", Status{OnBattery: true, Percent: 20}, false},
		{"battery low", Status{OnBattery: true, Percent: 19}, true},
		{"battery unknown", Status{OnBattery: true, Percent: -1}, false},
		{"thermal", Status{Percent: -1, Thermal: true}, true},
	} {
		got, why := tc.st.Constrained()
		if got != tc.want || (got && why == "") {
			t.Errorf("%s: got %v %q", tc.name, got, why)
		}
	}
}

func TestParsePmset(t *testing.T) {
	st := parsePmsetBatt("Now drawing from 'Battery Power'\n -InternalBattery-0 (id=1)\t17%; discharging; 1:02 remaining present: true\n")
	if !st.OnBattery || st.Percent != 17 {
		t.Fatalf("batt: %+v", st)
	}
	st = parsePmsetBatt("Now drawing from 'AC Power'\n -InternalBattery-0\t80%; charging\n")
	if st.OnBattery || st.Percent != 80 {
		t.Fatalf("ac: %+v", st)
	}
	if !parsePmsetTherm("CPU_Scheduler_Limit \t= 100\nCPU_Speed_Limit \t= 70\n") {
		t.Fatal("limited CPU not seen as thermal pressure")
	}
	if parsePmsetTherm("Note: No thermal warning level has been recorded\nCPU_Speed_Limit \t= 100\n") {
		t.Fatal("unlimited CPU seen as thermal pressure")
	}
}

func TestFromSupplies(t *testing.T) {
	bat := []linuxSupply{{Type: "Battery\n", Status: "Discharging\n", Capacity: "12\n"}}
	if st := fromSupplies(bat, false); !st.OnBattery || st.Percent != 12 {
		t.Fatalf("%+v", st)
	}
	if st := fromSupplies(bat, true); st.OnBattery {
		t.Fatalf("mains online: %+v", st)
	}
}
