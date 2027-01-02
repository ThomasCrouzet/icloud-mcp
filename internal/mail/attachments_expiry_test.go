package mail

import (
	"testing"
	"testing/synctest"
	"time"
)

// The content leaves memory at the deadline, without another call. The bubble
// of synctest has its own clock.
func TestAStagedAttachmentLeavesMemoryAtItsDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client := &Client{now: time.Now, staging: newStagingStore()}
		client.config.EnableDrafts = true
		stage := func(input StageInput) StageResult {
			t.Helper()
			result, err := client.StageAttachment(t.Context(), input)
			if err != nil {
				t.Fatal(err)
			}
			return result
		}
		held := func(files, bytes int) {
			t.Helper()
			synctest.Wait()
			client.staging.mu.Lock()
			defer client.staging.mu.Unlock()
			if len(client.staging.files) != files || client.staging.total != bytes {
				t.Fatalf("memory = %d files, %d bytes, want %d, %d", len(client.staging.files), client.staging.total, files, bytes)
			}
		}
		first := stage(StageInput{Filename: "a.txt", ContentType: "text/plain", Data: "AAAA"})
		stage(StageInput{Filename: "b.txt", ContentType: "text/plain", Data: "AAAA"})
		time.Sleep(StagedAttachmentTTL - time.Second)
		held(2, 6)
		// A later chunk moves the deadline of its own file only.
		stage(StageInput{Handle: first.Handle, Data: "AAAA"})
		time.Sleep(time.Second)
		held(1, 6)
		// A draft holds its own copy, so the deadline does not change it.
		copies, err := client.staging.snapshot([]string{first.Handle}, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(StagedAttachmentTTL)
		held(0, 0)
		if len(copies) != 1 || len(copies[0].Data) != 6 {
			t.Fatalf("draft copy = %+v", copies)
		}
		client.staging.release([]string{first.Handle})
		held(0, 0)
	})
}
