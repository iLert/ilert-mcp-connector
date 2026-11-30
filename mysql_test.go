package main

import "testing"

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
