package main

import "testing"

func TestParseJob(t *testing.T) {
	job, err := parseJob(`2138330:2138330:123456=E:\Localization\ep1 files.txt`)
	if err != nil || job.appID != 2138330 || job.depotID != 2138330 || job.manifestID != 123456 || job.listPath != `E:\Localization\ep1 files.txt` {
		t.Fatalf("parseJob = %+v, %v", job, err)
	}
	job, err = parseJob("1091500:1091501")
	if err != nil || job.appID != 1091500 || job.depotID != 1091501 || job.manifestID != 0 || job.listPath != "" {
		t.Fatalf("parseJob = %+v, %v", job, err)
	}
	for _, invalid := range []string{"1", "1:0", "1:4294967296", "1:2:", "1:2=", "1:2:3:4"} {
		if _, err := parseJob(invalid); err == nil {
			t.Errorf("parseJob(%q) accepted invalid job", invalid)
		}
	}
}
