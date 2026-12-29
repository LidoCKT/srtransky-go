package cli

import "testing"

func TestParseArgs(t *testing.T) {
	opts, err := ParseArgs([]string{"46_OTA_MIZUKI", "-o", "OUT.ts", "-t", "16", "--merge=yes"})
	if err != nil {
		t.Fatal(err)
	}
	if opts.Room != "46_OTA_MIZUKI" || opts.Output != "OUT.ts" || opts.Threads != 16 || opts.Merge != "yes" {
		t.Fatalf("%+v", opts)
	}
	if _, err := ParseArgs([]string{"--recorder", "foo"}); err == nil {
		t.Fatal("expected recorder error")
	}
}

func TestRoomKey(t *testing.T) {
	if RoomKey("https://www.showroom-live.com/46_OTA_MIZUKI") != "46_OTA_MIZUKI" {
		t.Fatal(RoomKey("https://www.showroom-live.com/46_OTA_MIZUKI"))
	}
	if RoomKey("  tiitotokyo1611  ") != "tiitotokyo1611" {
		t.Fatal(RoomKey("  tiitotokyo1611  "))
	}
}

func TestVerboseQuiet(t *testing.T) {
	opts, err := ParseArgs([]string{"room", "-q"})
	if err != nil || !opts.Quiet || opts.Verbose {
		t.Fatalf("%+v %v", opts, err)
	}
	opts, err = ParseArgs([]string{"room", "--verbose"})
	if err != nil || !opts.Verbose {
		t.Fatalf("%+v %v", opts, err)
	}
	if _, err := ParseArgs([]string{"room", "-v", "-q"}); err == nil {
		t.Fatal("expected conflict error")
	}
}
