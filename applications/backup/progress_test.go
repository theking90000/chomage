package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/theking90000/chomage/applications/backup/restic"
)

func TestProgress(t *testing.T) {
	for _, op := range []string{"Backup", "Restore"} {
		t.Run(op, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				input, writer := io.Pipe()
				var logs bytes.Buffer
				result := make(chan report, 1)
				go func() { result <- restic.Summary(input, op, &logs) }()
				synctest.Wait()
				time.Sleep(9 * time.Second)
				synctest.Wait()
				if logs.Len() != 0 {
					t.Fatal("early progress", logs.String())
				}
				fmt.Fprintln(writer, `{"message_type":"status","percent_done":0.1}`)
				counters := `"bytes_done":42,"files_done":2,"seconds_remaining":12`
				if op == "Restore" {
					counters = `"bytes_restored":42,"files_restored":2`
				}
				fmt.Fprintf(writer, "{\"message_type\":\"status\",\"percent_done\":0.42,\"total_bytes\":100,\"total_files\":5,\"current_files\":[\"private.txt\"],%s}\n", counters)
				fmt.Fprintln(writer, `{"message_type":"error","item":"private.txt"}`)
				synctest.Wait()
				time.Sleep(11 * time.Second)
				synctest.Wait()
				if strings.Contains(logs.String(), "private") || strings.Count(logs.String(), "\n") != 2 {
					t.Fatal(logs.String())
				}
				for i, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
					var entry map[string]any
					if err := json.Unmarshal([]byte(line), &entry); err != nil {
						t.Fatal(err)
					}
					if entry["operation"] != op || entry["event"] != "progress" || entry["elapsedSeconds"] != float64((i+1)*10) || entry["percentage"] != 42.0 || entry["bytesProcessed"] != 42.0 || entry["filesProcessed"] != 2.0 || entry["bytesTotal"] != 100.0 || entry["filesTotal"] != 5.0 {
						t.Fatal(entry)
					}
					if op == "Backup" && entry["remainingSeconds"] != 12.0 {
						t.Fatal(entry)
					}
				}
				fmt.Fprintf(writer, `{"message_type":"summary","snapshot_id":"%s","total_bytes_processed":100,"bytes_restored":100}`, strings.Repeat("a", 64))
				writer.Close()
				if r := <-result; r.Reason != "Completed" || r.BytesProcessed != 100 {
					t.Fatal(r)
				}
				time.Sleep(10 * time.Second)
				synctest.Wait()
				if strings.Count(logs.String(), "\n") != 2 {
					t.Fatal("extra log after completion")
				}
			})
		})
	}
}
