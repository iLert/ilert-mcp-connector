package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"net/http"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog/log"
)

type ClickHouseHandler struct {
	config ClickHouseConfig
	conn   driver.Conn
}

func clickHouseOptions(config ClickHouseConfig) *clickhouse.Options {
	return &clickhouse.Options{
		Addr: []string{fmt.Sprintf("%s:%s", config.Host, config.Port)},
		Auth: clickhouse.Auth{
			Username: config.User,
			Password: config.Password,
			Database: config.Database,
		},
		// The driver dials without the request's context and waits 30 seconds by default.
		DialTimeout: 5 * time.Second,
	}
}

func NewClickHouseHandler(config ClickHouseConfig) *ClickHouseHandler {
	// Open only validates the options; connections are made on demand, so the handler recovers when
	// ClickHouse becomes reachable after the connector started.
	conn, err := clickhouse.Open(clickHouseOptions(config))
	if err != nil {
		log.Error().Err(err).Msg("Invalid ClickHouse connection options")
		return &ClickHouseHandler{
			config: config,
			conn:   nil,
		}
	}

	return &ClickHouseHandler{
		config: config,
		conn:   conn,
	}
}

func checkClickHouseConnection(config ClickHouseConfig) error {
	conn, err := clickhouse.Open(clickHouseOptions(config))
	if err != nil {
		return err
	}
	defer conn.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	return conn.Ping(ctx)
}

func (h *ClickHouseHandler) GetDatabases(c *gin.Context) {
	if h.conn == nil {
		log.Error().Msg("ClickHouse connection not available")
		c.JSON(http.StatusServiceUnavailable, ErrorResponse{Error: "ClickHouse connection not available"})
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	rows, err := h.conn.Query(ctx, "SHOW DATABASES")
	recordClickHouseOperation("get_databases", err)
	if err != nil {
		log.Error().Err(err).Msg("Failed to query ClickHouse databases")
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

func (h *ClickHouseHandler) GetTables(c *gin.Context) {
	if h.conn == nil {
		log.Error().Msg("ClickHouse connection not available")
		c.JSON(http.StatusServiceUnavailable, ErrorResponse{Error: "ClickHouse connection not available"})
		return
	}

	database, ok := validateClickHouseDatabaseParam(c)
	if !ok {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	rows, err := h.conn.Query(ctx, "SELECT name FROM system.tables WHERE database = ?", database)
	recordClickHouseOperation("get_tables", err)
	if err != nil {
		log.Error().Err(err).Str("database", database).Msg("Failed to query ClickHouse tables")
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

func (h *ClickHouseHandler) DescribeTable(c *gin.Context) {
	if h.conn == nil {
		log.Error().Msg("ClickHouse connection not available")
		c.JSON(http.StatusServiceUnavailable, ErrorResponse{Error: "ClickHouse connection not available"})
		return
	}

	database, ok := validateClickHouseDatabaseParam(c)
	if !ok {
		return
	}
	table, ok := validateClickHouseTableParam(c)
	if !ok {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	query := `
		SELECT
			name, type, default_kind, default_expression, comment, compression_codec
		FROM system.columns
		WHERE database = ? AND table = ?
		ORDER BY position
	`

	rows, err := h.conn.Query(ctx, query, database, table)
	recordClickHouseOperation("describe_table", err)
	if err != nil {
		log.Error().Err(err).Str("database", database).Str("table", table).Msg("Failed to describe ClickHouse table")
		c.JSON(http.StatusInternalServerError, ErrorResponse{Error: err.Error()})
		return
	}
	defer rows.Close()

	columns := make([]ClickHouseColumnInfo, 0)
	for rows.Next() {
		var col ClickHouseColumnInfo
		var defaultKind, defaultExpr, comment, codecExpr *string

		err := rows.Scan(&col.Name, &col.Type, &defaultKind, &defaultExpr, &comment, &codecExpr)
		if err != nil {
			log.Error().Err(err).Str("database", database).Str("table", table).Msg("Failed to scan table column")
			c.JSON(http.StatusInternalServerError, ErrorResponse{Error: err.Error()})
			return
		}

		if defaultKind != nil && *defaultKind != "" {
			col.DefaultKind = defaultKind
		}
		if defaultExpr != nil && *defaultExpr != "" {
			col.DefaultExpr = defaultExpr
		}
		if comment != nil && *comment != "" {
			col.Comment = comment
		}
		if codecExpr != nil && *codecExpr != "" {
			col.CodecExpr = codecExpr
		}

		columns = append(columns, col)
	}

	if err := rows.Err(); err != nil {
		log.Error().Err(err).Str("database", database).Str("table", table).Msg("Error iterating table column rows")
		c.JSON(http.StatusInternalServerError, ErrorResponse{Error: err.Error()})
		return
	}

	// Get table info
	infoQuery := `
		SELECT
			engine, total_rows, total_bytes, primary_key, sorting_key, partition_key
		FROM system.tables
		WHERE database = ? AND name = ?
	`

	var engine, primaryKey, sortingKey, partitionKey string
	var totalRows, totalBytes *uint64 // Nullable(UInt64)

	err = h.conn.QueryRow(ctx, infoQuery, database, table).Scan(&engine, &totalRows, &totalBytes, &primaryKey, &sortingKey, &partitionKey)
	if errors.Is(err, sql.ErrNoRows) {
		log.Warn().Str("database", database).Str("table", table).Msg("ClickHouse table not found")
		c.JSON(http.StatusNotFound, ErrorResponse{Error: "table not found"})
		return
	}
	if err != nil {
		log.Error().Err(err).Str("database", database).Str("table", table).Msg("Failed to get table info")
		c.JSON(http.StatusInternalServerError, ErrorResponse{Error: err.Error()})
		return
	}

	response := map[string]interface{}{
		"database": database,
		"table":    table,
		"columns":  columns,
		"info": ClickHouseTableInfo{
			Database:     database,
			Table:        table,
			Engine:       engine,
			TotalRows:    totalRows,
			TotalBytes:   totalBytes,
			PrimaryKey:   primaryKey,
			SortingKey:   sortingKey,
			PartitionKey: partitionKey,
		},
	}

	c.JSON(http.StatusOK, response)
}

func (h *ClickHouseHandler) GetMetrics(c *gin.Context) {
	if h.conn == nil {
		log.Error().Msg("ClickHouse connection not available")
		c.JSON(http.StatusServiceUnavailable, ErrorResponse{Error: "ClickHouse connection not available"})
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// A system table that fails below is only logged, as the user may lack the grant for it. The ping
	// tells an unreachable ClickHouse apart, instead of answering 200 with no metrics.
	if err := h.conn.Ping(ctx); err != nil {
		recordClickHouseOperation("get_metrics", err)
		log.Error().Err(err).Msg("Failed to reach ClickHouse")
		c.JSON(http.StatusInternalServerError, ErrorResponse{Error: err.Error()})
		return
	}

	metrics := ClickHouseMetrics{}

	metricsRows, err := h.conn.Query(ctx, "SELECT metric, value FROM system.metrics")
	if err == nil {
		defer metricsRows.Close()
		skipped := skippedRows{table: "system.metrics"}
		metricsMap := make(map[string]float64)
		for metricsRows.Next() {
			var metric string
			var value int64 // system.metrics.value is Int64
			if err := metricsRows.Scan(&metric, &value); err != nil {
				skipped.add(err)
				continue
			}
			metricsMap[metric] = float64(value)
		}
		skipped.log()
		if err := metricsRows.Err(); err != nil {
			log.Error().Err(err).Msg("Error iterating ClickHouse system.metrics rows")
		}
		metrics.Metrics = metricsMap
	} else {
		logSystemTableError("system.metrics", err)
	}

	// Get system.events
	eventsRows, err := h.conn.Query(ctx, "SELECT event, value FROM system.events")
	if err == nil {
		defer eventsRows.Close()
		skipped := skippedRows{table: "system.events"}
		eventsMap := make(map[string]uint64)
		for eventsRows.Next() {
			var event string
			var value uint64
			if err := eventsRows.Scan(&event, &value); err != nil {
				skipped.add(err)
				continue
			}
			eventsMap[event] = value
		}
		skipped.log()
		if err := eventsRows.Err(); err != nil {
			log.Error().Err(err).Msg("Error iterating ClickHouse system.events rows")
		}
		metrics.Events = eventsMap
	} else {
		logSystemTableError("system.events", err)
	}

	// Get system.asynchronous_metrics
	asyncRows, err := h.conn.Query(ctx, "SELECT metric, value FROM system.asynchronous_metrics")
	if err == nil {
		defer asyncRows.Close()
		skipped := skippedRows{table: "system.asynchronous_metrics"}
		asyncMap := make(map[string]float64)
		for asyncRows.Next() {
			var metric string
			var value float64
			if err := asyncRows.Scan(&metric, &value); err != nil {
				skipped.add(err)
				continue
			}
			// NaN and ±Inf (e.g. DiskAvailable on some disks) cannot be encoded as JSON.
			if isFinite(value) {
				asyncMap[metric] = value
			}
		}
		skipped.log()
		if err := asyncRows.Err(); err != nil {
			log.Error().Err(err).Msg("Error iterating ClickHouse system.asynchronous_metrics rows")
		}
		metrics.AsynchronousMetrics = asyncMap
	} else {
		logSystemTableError("system.asynchronous_metrics", err)
	}

	// Get system.replicas (replication status). The casts keep the Go types stable across ClickHouse
	// versions, which have changed the widths of some of these columns.
	replicasRows, err := h.conn.Query(ctx, `
		SELECT
			database, table, toUInt8(is_leader), toUInt8(is_readonly), toUInt8(is_session_expired),
			toUInt32(future_parts), toUInt32(parts_to_check), zookeeper_path, replica_path,
			toInt32(columns_version), toUInt32(queue_size), toUInt32(inserts_in_queue), toUInt32(merges_in_queue),
			toUInt64(log_max_index), toUInt64(log_pointer), toUInt32(total_replicas), toUInt32(active_replicas),
			toUInt64(lost_part_count)
		FROM system.replicas
	`)
	if err == nil {
		defer replicasRows.Close()
		skipped := skippedRows{table: "system.replicas"}
		replicas := make([]ClickHouseReplica, 0)
		for replicasRows.Next() {
			var replica ClickHouseReplica
			err := replicasRows.Scan(
				&replica.Database, &replica.Table, &replica.IsLeader, &replica.IsReadonly,
				&replica.IsSessionExpired, &replica.FutureParts, &replica.PartsToCheck,
				&replica.ZookeeperPath, &replica.ReplicaPath, &replica.ColumnsVersion,
				&replica.QueueSize, &replica.InsertsInQueue, &replica.MergesInQueue,
				&replica.LogMaxIndex, &replica.LogPointer, &replica.TotalReplicas,
				&replica.ActiveReplicas, &replica.LostPartCount,
			)
			if err != nil {
				skipped.add(err)
				continue
			}
			replicas = append(replicas, replica)
		}
		skipped.log()
		if err := replicasRows.Err(); err != nil {
			log.Error().Err(err).Msg("Error iterating ClickHouse system.replicas rows")
		}
		if len(replicas) > 0 {
			metrics.Replicas = replicas
		}
	} else {
		logSystemTableError("system.replicas", err)
	}

	// Get system.processes (running queries)
	processesRows, err := h.conn.Query(ctx, `
		SELECT
			query_id, user, toString(address), elapsed, read_rows, read_bytes,
			total_rows_approx, written_rows, written_bytes, toInt64(memory_usage), query
		FROM system.processes
	`)
	if err == nil {
		defer processesRows.Close()
		skipped := skippedRows{table: "system.processes"}
		processes := make([]ClickHouseProcess, 0)
		for processesRows.Next() {
			var process ClickHouseProcess
			err := processesRows.Scan(
				&process.QueryID, &process.User, &process.Address, &process.Elapsed,
				&process.ReadRows, &process.ReadBytes, &process.TotalRows,
				&process.WrittenRows, &process.WrittenBytes, &process.MemoryUsage,
				&process.Query,
			)
			if err != nil {
				skipped.add(err)
				continue
			}
			processes = append(processes, process)
		}
		skipped.log()
		if err := processesRows.Err(); err != nil {
			log.Error().Err(err).Msg("Error iterating ClickHouse system.processes rows")
		}
		if len(processes) > 0 {
			metrics.Processes = processes
		}
	} else {
		logSystemTableError("system.processes", err)
	}

	// Get system.merges (merge operations)
	mergesRows, err := h.conn.Query(ctx, `
		SELECT
			database, table, elapsed, progress, num_parts,
			rows_read, bytes_read_uncompressed, rows_written, bytes_written_uncompressed, toUInt64(memory_usage)
		FROM system.merges
	`)
	if err == nil {
		defer mergesRows.Close()
		skipped := skippedRows{table: "system.merges"}
		merges := make([]ClickHouseMerge, 0)
		for mergesRows.Next() {
			var merge ClickHouseMerge
			err := mergesRows.Scan(
				&merge.Database, &merge.Table, &merge.Elapsed, &merge.Progress,
				&merge.NumPartsToMerge, &merge.RowsRead, &merge.BytesRead,
				&merge.RowsWritten, &merge.BytesWritten, &merge.MemoryUsage,
			)
			if err != nil {
				skipped.add(err)
				continue
			}
			merges = append(merges, merge)
		}
		skipped.log()
		if err := mergesRows.Err(); err != nil {
			log.Error().Err(err).Msg("Error iterating ClickHouse system.merges rows")
		}
		if len(merges) > 0 {
			metrics.Merges = merges
		}
	} else {
		logSystemTableError("system.merges", err)
	}

	// Get system.mutations (mutation operations)
	mutationsRows, err := h.conn.Query(ctx, `
		SELECT
			database, table, mutation_id, command, create_time, toString(block_numbers.number),
			toInt64(parts_to_do), is_done, latest_failed_part, latest_fail_time, latest_fail_reason
		FROM system.mutations
	`)
	if err == nil {
		defer mutationsRows.Close()
		skipped := skippedRows{table: "system.mutations"}
		mutations := make([]ClickHouseMutation, 0)
		for mutationsRows.Next() {
			var mutation ClickHouseMutation
			var createTime, latestFailTime time.Time
			var latestFailedPart, latestFailReason string
			err := mutationsRows.Scan(
				&mutation.Database, &mutation.Table, &mutation.MutationID, &mutation.Command,
				&createTime, &mutation.BlockNumbers, &mutation.PartsToDo, &mutation.IsDone,
				&latestFailedPart, &latestFailTime, &latestFailReason,
			)
			if err != nil {
				skipped.add(err)
				continue
			}
			mutation.CreateTime = createTime.UTC().Format(time.RFC3339)
			if latestFailedPart != "" {
				mutation.LatestFailedPart = &latestFailedPart
			}
			// latest_fail_time is 1970-01-01 when the mutation has not failed.
			if latestFailTime.Unix() > 0 {
				failTime := latestFailTime.UTC().Format(time.RFC3339)
				mutation.LatestFailTime = &failTime
			}
			if latestFailReason != "" {
				mutation.LatestFailReason = &latestFailReason
			}
			mutations = append(mutations, mutation)
		}
		skipped.log()
		if err := mutationsRows.Err(); err != nil {
			log.Error().Err(err).Msg("Error iterating ClickHouse system.mutations rows")
		}
		if len(mutations) > 0 {
			metrics.Mutations = mutations
		}
	} else {
		logSystemTableError("system.mutations", err)
	}

	recordClickHouseOperation("get_metrics", nil)
	c.JSON(http.StatusOK, metrics)
}

func logSystemTableError(table string, err error) {
	log.Warn().Err(err).Str("table", table).Msg("Failed to query ClickHouse system table")
}

// skippedRows counts the rows of a system table that could not be scanned, so the error is logged
// once per table instead of once per row.
type skippedRows struct {
	table string
	count int
	err   error
}

func (s *skippedRows) add(err error) {
	if s.count == 0 {
		s.err = err
	}
	s.count++
}

func (s *skippedRows) log() {
	if s.count > 0 {
		log.Warn().Err(s.err).Str("table", s.table).Int("rows", s.count).Msg("Skipped ClickHouse rows that could not be scanned")
	}
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}
