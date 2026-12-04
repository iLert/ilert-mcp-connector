package main

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	_ "github.com/go-sql-driver/mysql"
	"github.com/rs/zerolog/log"
)

type MySQLHandler struct {
	config MySQLConfig
	db     *sql.DB
}

func NewMySQLHandler(config MySQLConfig) *MySQLHandler {
	dsn := fmt.Sprintf("%s:%s@tcp(%s:%s)/%s",
		config.User,
		config.Password,
		config.Host,
		config.Port,
		config.Database,
	)

	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return &MySQLHandler{
			config: config,
			db:     nil,
		}
	}

	db.SetMaxOpenConns(25)
	db.SetMaxIdleConns(10)
	db.SetConnMaxLifetime(5 * time.Minute)
	db.SetConnMaxIdleTime(2 * time.Minute)

	return &MySQLHandler{
		config: config,
		db:     db,
	}
}

func checkMySQLConnection(config MySQLConfig) error {
	dsn := fmt.Sprintf("%s:%s@tcp(%s:%s)/%s",
		config.User,
		config.Password,
		config.Host,
		config.Port,
		config.Database,
	)

	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return err
	}
	defer db.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	return db.PingContext(ctx)
}

func (h *MySQLHandler) GetDatabases(c *gin.Context) {
	if h.db == nil {
		log.Error().Msg("MySQL connection not available")
		c.JSON(http.StatusServiceUnavailable, ErrorResponse{Error: "MySQL connection not available"})
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	rows, err := h.db.QueryContext(ctx, "SHOW DATABASES")
	recordMySQLOperation("get_databases", err)
	updateMySQLConnectionMetrics(h.db)
	if err != nil {
		log.Error().Err(err).Msg("Failed to query MySQL databases")
		c.JSON(http.StatusInternalServerError, ErrorResponse{Error: err.Error()})
		return
	}
	defer rows.Close()

	databases := make([]string, 0)
	for rows.Next() {
		var dbName string
		if err := rows.Scan(&dbName); err != nil {
			log.Error().Err(err).Msg("Failed to scan database name")
			c.JSON(http.StatusInternalServerError, ErrorResponse{Error: err.Error()})
			return
		}
		databases = append(databases, dbName)
	}

	if err := rows.Err(); err != nil {
		log.Error().Err(err).Msg("Error iterating database rows")
		c.JSON(http.StatusInternalServerError, ErrorResponse{Error: err.Error()})
		return
	}

	c.JSON(http.StatusOK, DatabasesResponse{Databases: databases})
}

func (h *MySQLHandler) GetTables(c *gin.Context) {
	if h.db == nil {
		log.Error().Msg("MySQL connection not available")
		c.JSON(http.StatusServiceUnavailable, ErrorResponse{Error: "MySQL connection not available"})
		return
	}

	database, ok := validateMySQLDatabaseParam(c)
	if !ok {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Identifiers cannot be bound as parameters; the name is validated and quoted (see identifiers.go).
	query := "SHOW TABLES FROM " + quoteMySQLIdentifier(database) //nolint:gosec // G202: validated, quoted identifier
	rows, err := h.db.QueryContext(ctx, query)
	recordMySQLOperation("get_tables", err)
	updateMySQLConnectionMetrics(h.db)
	if err != nil {
		log.Error().Err(err).Str("database", database).Msg("Failed to query MySQL tables")
		c.JSON(http.StatusInternalServerError, ErrorResponse{Error: err.Error()})
		return
	}
	defer rows.Close()

	tables := make([]string, 0)
	for rows.Next() {
		var tableName string
		if err := rows.Scan(&tableName); err != nil {
			log.Error().Err(err).Str("database", database).Msg("Failed to scan table name")
			c.JSON(http.StatusInternalServerError, ErrorResponse{Error: err.Error()})
			return
		}
		tables = append(tables, tableName)
	}

	if err := rows.Err(); err != nil {
		log.Error().Err(err).Str("database", database).Msg("Error iterating table rows")
		c.JSON(http.StatusInternalServerError, ErrorResponse{Error: err.Error()})
		return
	}

	c.JSON(http.StatusOK, TablesResponse{
		Database: database,
		Tables:   tables,
	})
}

func (h *MySQLHandler) DescribeTable(c *gin.Context) {
	if h.db == nil {
		log.Error().Msg("MySQL connection not available")
		c.JSON(http.StatusServiceUnavailable, ErrorResponse{Error: "MySQL connection not available"})
		return
	}

	database, ok := validateMySQLDatabaseParam(c)
	if !ok {
		return
	}
	table, ok := validateMySQLTableParam(c)
	if !ok {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Identifiers cannot be bound as parameters; the names are validated and quoted (see identifiers.go).
	query := "DESCRIBE " + quoteMySQLIdentifier(database) + "." + quoteMySQLIdentifier(table) //nolint:gosec // G202: validated, quoted identifiers
	rows, err := h.db.QueryContext(ctx, query)
	recordMySQLOperation("describe_table", err)
	updateMySQLConnectionMetrics(h.db)
	if err != nil {
		log.Error().Err(err).Str("database", database).Str("table", table).Msg("Failed to describe MySQL table")
		c.JSON(http.StatusInternalServerError, ErrorResponse{Error: err.Error()})
		return
	}
	defer rows.Close()

	columns := make([]ColumnInfo, 0)
	for rows.Next() {
		var field, fieldType, null, key, defaultValue sql.NullString
		var extra sql.NullString

		err := rows.Scan(&field, &fieldType, &null, &key, &defaultValue, &extra)
		if err != nil {
			log.Error().Err(err).Str("database", database).Str("table", table).Msg("Failed to scan table column")
			c.JSON(http.StatusInternalServerError, ErrorResponse{Error: err.Error()})
			return
		}

		column := ColumnInfo{
			Field: field.String,
			Type:  fieldType.String,
			Null:  null.String,
			Key:   key.String,
		}

		if defaultValue.Valid {
			column.Default = &defaultValue.String
		}
		if extra.Valid {
			column.Extra = &extra.String
		}

		columns = append(columns, column)
	}

	if err := rows.Err(); err != nil {
		log.Error().Err(err).Str("database", database).Str("table", table).Msg("Error iterating table column rows")
		c.JSON(http.StatusInternalServerError, ErrorResponse{Error: err.Error()})
		return
	}

	// Get table status
	var engine, rowFormat, tableRows, avgRowLength, dataLength, indexLength, dataFree, autoIncrement, tableCollation, tableComment sql.NullString

	statusQuery := `SELECT ENGINE, ROW_FORMAT, TABLE_ROWS, AVG_ROW_LENGTH, DATA_LENGTH, INDEX_LENGTH,
			DATA_FREE, AUTO_INCREMENT, TABLE_COLLATION, TABLE_COMMENT
		FROM information_schema.TABLES
		WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ?`
	err = h.db.QueryRowContext(ctx, statusQuery, database, table).Scan(
		&engine, &rowFormat, &tableRows, &avgRowLength, &dataLength,
		&indexLength, &dataFree, &autoIncrement, &tableCollation, &tableComment,
	)

	response := TableDetailResponse{
		Database: database,
		Table:    table,
		Columns:  columns,
	}

	if err == nil {
		response.Status = &TableStatus{
			Engine:         engine.String,
			RowFormat:      rowFormat.String,
			TableRows:      tableRows.String,
			AvgRowLength:   avgRowLength.String,
			DataLength:     dataLength.String,
			IndexLength:    indexLength.String,
			DataFree:       dataFree.String,
			AutoIncrement:  autoIncrement.String,
			TableCollation: tableCollation.String,
			TableComment:   tableComment.String,
		}
	}

	c.JSON(http.StatusOK, response)
}

func (h *MySQLHandler) GetMetrics(c *gin.Context) {
	if h.db == nil {
		log.Error().Msg("MySQL connection not available")
		c.JSON(http.StatusServiceUnavailable, ErrorResponse{Error: "MySQL connection not available"})
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	metrics := MetricsResponse{}

	innodbRows, err := h.db.QueryContext(ctx, "SHOW STATUS LIKE 'Innodb%'")
	if err == nil {
		defer innodbRows.Close()
		innodbStats := make(map[string]string)
		for innodbRows.Next() {
			var variable, value string
			if err := innodbRows.Scan(&variable, &value); err == nil {
				innodbStats[variable] = value
			}
		}
		if err := innodbRows.Err(); err != nil {
			log.Error().Err(err).Msg("Error iterating MySQL InnoDB status rows")
		}
		metrics.InnoDB = innodbStats
	}

	// Get global status
	globalRows, err := h.db.QueryContext(ctx, "SHOW GLOBAL STATUS")
	if err == nil {
		defer globalRows.Close()
		globalStats := make(map[string]string)
		for globalRows.Next() {
			var variable, value string
			if err := globalRows.Scan(&variable, &value); err == nil {
				globalStats[variable] = value
			}
		}
		if err := globalRows.Err(); err != nil {
			log.Error().Err(err).Msg("Error iterating MySQL global status rows")
		}
		metrics.Global = globalStats
	}

	// Get global variables
	variableRows, err := h.db.QueryContext(ctx, "SHOW GLOBAL VARIABLES")
	if err == nil {
		defer variableRows.Close()
		variables := make(map[string]string)
		for variableRows.Next() {
			var variable, value string
			if err := variableRows.Scan(&variable, &value); err == nil {
				variables[variable] = value
			}
		}
		if err := variableRows.Err(); err != nil {
			log.Error().Err(err).Msg("Error iterating MySQL global variables rows")
		}
		metrics.Variables = variables
	}

	// Get process list (current queries)
	processRows, err := h.db.QueryContext(ctx, "SHOW PROCESSLIST")
	if err == nil {
		defer processRows.Close()
		processList := make([]ProcessInfo, 0)
		for processRows.Next() {
			var id, time int64
			var user, host, command string
			var db, state, info sql.NullString

			err := processRows.Scan(&id, &user, &host, &db, &command, &time, &state, &info)
			if err == nil {
				proc := ProcessInfo{
					ID:      id,
					User:    user,
					Host:    host,
					Command: command,
					Time:    time,
				}
				if db.Valid {
					proc.DB = &db.String
				}
				if state.Valid {
					proc.State = &state.String
				}
				if info.Valid {
					proc.Info = &info.String
				}
				processList = append(processList, proc)
			}
		}
		if err := processRows.Err(); err != nil {
			log.Error().Err(err).Msg("Error iterating MySQL process list rows")
		}
		metrics.ProcessList = processList
	}

	// Get replication status (slave status)
	replicationStatus := h.getReplicationStatus(ctx)
	if replicationStatus != nil {
		metrics.Replication = replicationStatus
	}

	// Extract connection statistics
	connStats := h.extractConnectionStats(metrics.Global, metrics.Variables)
	if connStats != nil {
		metrics.Connections = connStats
	}

	// Get lock information
	lockInfo := h.getLockInfo(ctx, metrics.ProcessList)
	if lockInfo != nil {
		metrics.Locks = lockInfo
	}

	recordMySQLOperation("get_metrics", nil)
	updateMySQLConnectionMetrics(h.db)
	c.JSON(http.StatusOK, metrics)
}

func (h *MySQLHandler) getReplicationStatus(ctx context.Context) *ReplicationStatus {
	// SHOW REPLICA STATUS exists since MySQL 8.0.22 and MariaDB 10.5.1; MySQL 8.4 removed SHOW SLAVE STATUS.
	if row := h.queryFirstRow(ctx, "SHOW REPLICA STATUS", "SHOW SLAVE STATUS"); row != nil {
		if status := replicaStatusFromRow(row); status != nil {
			return status
		}
	}

	// Not a replica: report the binary log position instead. SHOW BINARY LOG STATUS exists since
	// MySQL 8.2; MySQL 8.4 removed SHOW MASTER STATUS.
	if row := h.queryFirstRow(ctx, "SHOW BINARY LOG STATUS", "SHOW MASTER STATUS"); row != nil {
		file := rowString(row, "File")
		if file != nil {
			return &ReplicationStatus{
				MasterLogFile:    file,
				ReadMasterLogPos: rowInt64(row, "Position"),
			}
		}
	}

	return nil
}

// queryFirstRow runs the first of the statements the server accepts and returns its first row by
// column name. It returns nil if no statement succeeds or the result is empty.
func (h *MySQLHandler) queryFirstRow(ctx context.Context, statements ...string) map[string]interface{} {
	for _, statement := range statements {
		rows, err := h.db.QueryContext(ctx, statement)
		if err != nil {
			log.Debug().Err(err).Str("statement", statement).Msg("MySQL statement not available")
			continue
		}
		defer rows.Close()

		if !rows.Next() {
			if err := rows.Err(); err != nil {
				log.Error().Err(err).Str("statement", statement).Msg("Error reading MySQL replication status")
			}
			return nil
		}

		columns, err := rows.Columns()
		if err != nil {
			return nil
		}
		values := make([]interface{}, len(columns))
		valuePtrs := make([]interface{}, len(columns))
		for i := range values {
			valuePtrs[i] = &values[i]
		}
		if err := rows.Scan(valuePtrs...); err != nil {
			log.Error().Err(err).Str("statement", statement).Msg("Failed to scan MySQL replication status")
			return nil
		}

		row := make(map[string]interface{}, len(columns))
		for i, col := range columns {
			row[col] = values[i]
		}
		return row
	}
	return nil
}

// replicaStatusFromRow maps a row of SHOW REPLICA STATUS (Source_* and Replica_* columns) or
// SHOW SLAVE STATUS (Master_* and Slave_* columns) to the response fields.
func replicaStatusFromRow(row map[string]interface{}) *ReplicationStatus {
	status := &ReplicationStatus{
		MasterHost:          rowString(row, "Source_Host", "Master_Host"),
		MasterUser:          rowString(row, "Source_User", "Master_User"),
		MasterPort:          rowInt64(row, "Source_Port", "Master_Port"),
		SlaveIORunning:      rowString(row, "Replica_IO_Running", "Slave_IO_Running"),
		SlaveSQLRunning:     rowString(row, "Replica_SQL_Running", "Slave_SQL_Running"),
		SecondsBehindMaster: rowInt64(row, "Seconds_Behind_Source", "Seconds_Behind_Master"),
		MasterLogFile:       rowString(row, "Source_Log_File", "Master_Log_File"),
		ReadMasterLogPos:    rowInt64(row, "Read_Source_Log_Pos", "Read_Master_Log_Pos"),
		RelayLogFile:        rowString(row, "Relay_Log_File"),
		RelayLogPos:         rowInt64(row, "Relay_Log_Pos"),
		LastIOError:         rowString(row, "Last_IO_Error"),
		LastSQLError:        rowString(row, "Last_SQL_Error"),
	}

	// Only return if we got some meaningful data
	if status.MasterHost != nil || status.SlaveIORunning != nil {
		return status
	}
	return nil
}

// rowString returns the first non-empty value of the given columns as a string.
func rowString(row map[string]interface{}, keys ...string) *string {
	for _, key := range keys {
		switch v := row[key].(type) {
		case string:
			if v != "" {
				return &v
			}
		case []byte:
			if len(v) > 0 {
				s := string(v)
				return &s
			}
		}
	}
	return nil
}

// rowInt64 returns the first value of the given columns that is an integer.
func rowInt64(row map[string]interface{}, keys ...string) *int64 {
	for _, key := range keys {
		switch v := row[key].(type) {
		case int64:
			return &v
		case int32:
			i := int64(v)
			return &i
		case int:
			i := int64(v)
			return &i
		case uint64:
			i := int64(v) //nolint:gosec // G115: positions and ports fit in int64
			return &i
		case []byte:
			if i, err := strconv.ParseInt(string(v), 10, 64); err == nil {
				return &i
			}
		}
	}
	return nil
}

func (h *MySQLHandler) extractConnectionStats(globalStatus, variables map[string]string) *ConnectionStats {
	if globalStatus == nil || variables == nil {
		return nil
	}

	stats := &ConnectionStats{}

	if val, ok := variables["max_connections"]; ok {
		stats.MaxConnections = val
	}
	if val, ok := globalStatus["Max_used_connections"]; ok {
		stats.MaxUsedConnections = val
	}
	if val, ok := globalStatus["Threads_connected"]; ok {
		stats.ThreadsConnected = val
	}
	if val, ok := globalStatus["Threads_running"]; ok {
		stats.ThreadsRunning = val
	}
	if val, ok := globalStatus["Aborted_connects"]; ok {
		stats.AbortedConnects = val
	}
	if val, ok := globalStatus["Connection_errors_max_connections"]; ok {
		stats.ConnectionErrorsMaxConnections = val
	}

	// Only return if we have at least some data
	if stats.MaxConnections != "" || stats.ThreadsConnected != "" {
		return stats
	}

	return nil
}

func (h *MySQLHandler) getLockInfo(ctx context.Context, processList []ProcessInfo) *LockInfo {
	if len(processList) == 0 {
		return nil
	}

	lockInfo := &LockInfo{}

	// Find queries that are waiting (State contains 'Locked' or 'Waiting')
	waitingQueries := make([]ProcessInfo, 0)
	for _, proc := range processList {
		if proc.State != nil {
			state := *proc.State
			if state == "Locked" || state == "Waiting for table metadata lock" ||
				state == "Waiting for lock" || state == "Waiting" {
				waitingQueries = append(waitingQueries, proc)
			}
		}
	}

	if len(waitingQueries) > 0 {
		lockInfo.WaitingQueries = waitingQueries
	}

	// Get InnoDB status (contains lock information). The result has the columns Type, Name and Status.
	var statusType, statusName string
	var innodbStatus sql.NullString
	err := h.db.QueryRowContext(ctx, "SHOW ENGINE INNODB STATUS").Scan(&statusType, &statusName, &innodbStatus)
	if err == nil && innodbStatus.Valid {
		status := innodbStatus.String
		lockInfo.InnoDBStatus = &status
		lockInfo.Deadlocks = latestDeadlock(status)
	}

	// Only return if we have meaningful data
	if len(lockInfo.WaitingQueries) > 0 || lockInfo.InnoDBStatus != nil {
		return lockInfo
	}

	return nil
}

// latestDeadlock returns the LATEST DETECTED DEADLOCK section of the InnoDB status, or nil if there is
// none. InnoDB prints that section only after it has detected a deadlock, and the TRANSACTIONS section
// right after it.
func latestDeadlock(status string) *string {
	_, section, found := strings.Cut(status, "\nLATEST DETECTED DEADLOCK\n------------------------\n")
	if !found {
		return nil
	}
	section, _, _ = strings.Cut(section, "\n------------\nTRANSACTIONS\n------------\n")
	section = strings.TrimSpace(section)
	return &section
}
