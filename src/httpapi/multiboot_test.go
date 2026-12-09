package httpapi

import "testing"

func TestParseBootSlotsAcceptsRealWorldShapes(t *testing.T) {
	body := []byte(`{"multiboot":true,"slots":[
	 {"slot":1,"bootCode":"STARTUP_1","label":"Slot 1","imagename":"OpenATV 7.4","current":true},
	 {"slot":"R","bootCode":"boot emmcflash0.kernel1 'root=/dev/mmcblk0p3 rw rootwait'","label":"Recovery","imagename":"Unknown","current":false},
	 {"slot":"2","bootCode":"","label":"","imagename":"","current":"0"}]}`)
	slots := parseBootSlots(body)
	if len(slots) != 3 {
		t.Fatalf("got %d slots: %+v", len(slots), slots)
	}
	if !slots[0].Current || slots[0].Slot != "1" || slots[0].Label != "Slot 1:OpenATV 7.4" {
		t.Errorf("slot 1: %+v", slots[0])
	}
	if slots[1].Label != "Recovery" || slots[1].Code == "" || slots[1].Current {
		t.Errorf("recovery: %+v", slots[1])
	}
	if slots[2].Label != "2" || slots[2].Current {
		t.Errorf("slot 2: %+v", slots[2])
	}
}

func TestParseBootSlotsRejectsControlCharacters(t *testing.T) {
	if got := parseBootSlots([]byte(`{"multiboot":true,"slots":[{"slot":"1","bootCode":"a\nb"}]}`)); len(got) != 0 {
		t.Errorf("control characters accepted: %+v", got)
	}
}
