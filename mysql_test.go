package main

import (
	"os"
	"strings"
	"testing"
)

// The testdata files are the Status column of SHOW ENGINE INNODB STATUS on MySQL 8.4, before and after
// a deadlock between two transactions.
func TestLatestDeadlock(t *testing.T) {
	status, err := os.ReadFile("testdata/innodb-status-deadlock.txt")
	if err != nil {
		t.Fatal(err)
	}

	deadlock := latestDeadlock(string(status))
	if deadlock == nil {
		t.Fatal("latestDeadlock() = nil, want the deadlock section")
	}
	if !strings.HasPrefix(*deadlock, "2026-12-04 10:10:03 ") || !strings.HasSuffix(*deadlock, "*** WE ROLL BACK TRANSACTION (2)") {
		t.Errorf("latestDeadlock() is not exactly the deadlock section:\n%s", *deadlock)
	}
	for _, want := range []string{"UPDATE t SET v=1 WHERE id=2", "UPDATE t SET v=2 WHERE id=1"} {
		if !strings.Contains(*deadlock, want) {
			t.Errorf("latestDeadlock() does not contain %q", want)
		}
	}

	status, err = os.ReadFile("testdata/innodb-status.txt")
	if err != nil {
		t.Fatal(err)
	}
	if deadlock := latestDeadlock(string(status)); deadlock != nil {
		t.Errorf("latestDeadlock() = %q without a deadlock, want nil", *deadlock)
	}
}

func TestRowInt64(t *testing.T) {
	for _, value := range []interface{}{int64(3306), int32(3306), 3306, uint64(3306), []byte("3306")} {
		if got := rowInt64(map[string]interface{}{"Port": value}, "Source_Port", "Port"); got == nil || *got != 3306 {
			t.Errorf("rowInt64(%T) = %v, want 3306", value, got)
		}
	}
	for _, value := range []interface{}{nil, "3306", []byte("")} {
		if got := rowInt64(map[string]interface{}{"Port": value}, "Port"); got != nil {
			t.Errorf("rowInt64(%#v) = %d, want nil", value, *got)
		}
	}
}

func TestReplicaStatusFromRow(t *testing.T) {
	tests := []struct {
		name string
		row  map[string]interface{}
	}{
		{"SHOW REPLICA STATUS", map[string]interface{}{
			"Source_Host": []byte("primary"), "Source_Port": []byte("3306"), "Replica_IO_Running": []byte("Yes"),
			"Seconds_Behind_Source": []byte("7"), "Read_Source_Log_Pos": []byte("1370"), "Last_IO_Error": []byte(""),
		}},
		{"SHOW SLAVE STATUS", map[string]interface{}{
			"Master_Host": []byte("primary"), "Master_Port": int64(3306), "Slave_IO_Running": "Yes",
			"Seconds_Behind_Master": int64(7), "Read_Master_Log_Pos": int64(1370), "Last_IO_Error": nil,
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			status := replicaStatusFromRow(tt.row)
			if status == nil {
				t.Fatal("replicaStatusFromRow() = nil")
			}
			if status.MasterHost == nil || *status.MasterHost != "primary" {
				t.Errorf("MasterHost = %v, want primary", status.MasterHost)
			}
			if status.MasterPort == nil || *status.MasterPort != 3306 {
				t.Errorf("MasterPort = %v, want 3306", status.MasterPort)
			}
			if status.SlaveIORunning == nil || *status.SlaveIORunning != "Yes" {
				t.Errorf("SlaveIORunning = %v, want Yes", status.SlaveIORunning)
			}
			if status.SecondsBehindMaster == nil || *status.SecondsBehindMaster != 7 {
				t.Errorf("SecondsBehindMaster = %v, want 7", status.SecondsBehindMaster)
			}
			if status.ReadMasterLogPos == nil || *status.ReadMasterLogPos != 1370 {
				t.Errorf("ReadMasterLogPos = %v, want 1370", status.ReadMasterLogPos)
			}
			if status.LastIOError != nil {
				t.Errorf("LastIOError = %q, want nil", *status.LastIOError)
			}
		})
	}

	if status := replicaStatusFromRow(map[string]interface{}{}); status != nil {
		t.Errorf("replicaStatusFromRow(empty) = %+v, want nil", status)
	}
}
