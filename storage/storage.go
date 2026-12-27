package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

var ErrNotFound = fmt.Errorf("not found")

type Storage interface {
	Find(ctx context.Context, namespace string, id any) (*Row, error)
	Query(ctx context.Context, namespace string, conditions ...Condition) (Rows, error)
	Insert(ctx context.Context, row *Row) error
	Update(ctx context.Context, row *Row) error
	Delete(ctx context.Context, namespace string, id int64) error
	Close() error
}

type Rows interface {
	Next() bool
	Scan(row *Row) error
	Close() error
}

type Metadata struct {
	Namespace    string    `json:"namespace"`
	Kind         string    `json:"kind"`
	Tags         []string  `json:"tags"`
	DateCreated  time.Time `json:"date_created"`
	DateModified time.Time `json:"date_modified"`
	ID           int64     `json:"id"`
}

func NewDBStorage(ctx context.Context, dsn string) (Storage, error) {
	db, err := sql.Open("sqlite3", dsn)
	if err != nil {
		return nil, err
	}

	_, err = db.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS things (namespace TEXT, kind TEXT, tags TEXT, date_created INT, date_modified INT, id INT, value1 TEXT, value2 TEXT, value3 TEXT, value4 TEXT, value5 TEXT, value6 TEXT, value7 TEXT, value8 TEXT, value9 TEXT)")
	if err != nil {
		return nil, err
	}

	_, err = db.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS things_v2 (namespace TEXT NOT NULL, kind TEXT NOT NULL, id INTEGER NOT NULL, summary TEXT NOT NULL, content TEXT, ref TEXT, number INTEGER, float REAL, bool INTEGER, time INTEGER, fields_json BLOB, tags TEXT NOT NULL, date_created INTEGER NOT NULL, date_modified INTEGER NOT NULL, PRIMARY KEY (namespace, kind, id))")
	if err != nil {
		return nil, err
	}

	return &dbStorage{db: db}, nil
}

type dbStorage struct {
	db *sql.DB
}

type dbRows struct {
	rows *sql.Rows
}

func (dbr *dbRows) Next() bool {
	return dbr.rows.Next()
}

func (dbr *dbRows) Close() error {
	return dbr.rows.Close()
}

func (dbs *dbStorage) Close() error {
	return dbs.db.Close()
}

// v2 sketch

func (dbs *dbStorage) Find(ctx context.Context, namespace string, id any) (*Row, error) {
	query := "SELECT namespace, kind, id, summary, content, ref, number, float, bool, time, fields_json, tags, date_created, date_modified FROM things_v2 WHERE namespace = ? and id = ?"
	rows, err := dbs.db.QueryContext(ctx, query, namespace, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	dbRows := dbRows{rows: rows}
	if !dbRows.Next() {
		return nil, ErrNotFound
	}

	var row Row
	err = dbRows.Scan(&row)
	if err != nil {
		return nil, fmt.Errorf("scan: %w", err)
	}

	return &row, nil
}

type Condition struct {
	expr string
	args []any
}

func (c Condition) Expr() string { return c.expr }
func (c Condition) Args() []any  { return c.args }

func Kind(kind string) Condition       { return Condition{expr: "kind = ?", args: []any{kind}} }
func Summary(summary string) Condition { return Condition{expr: "summary = ?", args: []any{summary}} }

func Gt(field string, val any) Condition { return Condition{expr: field + " > ?", args: []any{val}} }
func Lt(field string, val any) Condition { return Condition{expr: field + " < ?", args: []any{val}} }
func Match(field string, val string) Condition {
	return Condition{expr: field + " LIKE concat('%', ?, '%')", args: []any{val}}
}

func (dbs *dbStorage) Query(ctx context.Context, namespace string, conditions ...Condition) (Rows, error) {
	var query strings.Builder
	query.WriteString("SELECT namespace, kind, id, summary, content, ref, number, float, bool, time, fields_json, tags, date_created, date_modified FROM things_v2 WHERE namespace = ?")
	queryArgs := []any{namespace}

	for _, condition := range conditions {
		query.WriteString(" AND ")
		query.WriteString(condition.expr)
		args := condition.args
		if len(args) > 0 {
			queryArgs = append(queryArgs, args...)
		}
	}

	rows, err := dbs.db.QueryContext(ctx, query.String()+" ORDER BY date_created DESC", queryArgs...)
	if err != nil {
		return nil, err
	}

	return &dbRows{rows: rows}, nil
}

func (dbs *dbStorage) Insert(ctx context.Context, row *Row) error {
	if row.Namespace == "" {
		return fmt.Errorf("namespace cannot be empty")
	}
	if row.Kind == "" {
		return fmt.Errorf("kind cannot be empty")
	}
	if row.Summary == "" {
		return fmt.Errorf("summary cannot be empty")
	}

	row.ID = time.Now().Unix()*1000 + rand.Int63n(1000)
	row.DateCreated = time.Now().UTC().Truncate(time.Second)

	tags := row.Tags
	tags = append(tags, tagsFromString(row.Summary)...)
	if !row.NoGuessTags {
		if row.Content.Valid {
			tags = append(tags, tagsFromString(row.Content.String)...)
		}
	}
	slices.Sort(tags)
	tags = slices.Compact(tags)

	var timeValue sql.NullInt64 // convert time to int64 because otherwise sqlite stores a string
	if row.Time.Valid {
		timeValue.Int64 = row.Time.Time.UTC().Truncate(time.Second).Unix()
		timeValue.Valid = true
	}

	var fieldsJSON sql.NullString
	if row.Fields != nil {
		data, err := json.Marshal(row.Fields)
		if err != nil {
			return err
		}
		fieldsJSON.Valid = true
		fieldsJSON.String = string(data)
	}

	res, err := dbs.db.ExecContext(ctx, `INSERT INTO things_v2 (namespace, kind, id, summary, content, ref, number, float, bool, time, fields_json, tags, date_created, date_modified) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		row.Namespace, row.Kind, row.ID, row.Summary,
		row.Content, row.Ref, row.Number, row.Float, row.Bool, timeValue, fieldsJSON,
		strings.Join(tags, ","), row.DateCreated.Unix(), row.DateModified.Unix(),
	)
	if err != nil {
		return err
	}

	n, err := res.RowsAffected()
	if err != nil {
		return err
	}

	if n != 1 {
		return fmt.Errorf("expected %d changes, but %d changes happened", 1, n)
	}

	return nil
}

func (dbs *dbStorage) Update(ctx context.Context, row *Row) error {
	if row.Namespace == "" || row.Kind == "" {
		return fmt.Errorf("namespace and kind must be set")
	}
	if row.ID <= 0 {
		return fmt.Errorf("id must be set")
	}

	query := "UPDATE things_v2 SET date_modified = ?"
	queryArgs := make([]any, 0, 10)
	queryArgs = append(queryArgs, time.Now().UTC().Unix())

	query += ", summary = ?"
	queryArgs = append(queryArgs, row.Summary)

	query += ", content = ?"
	queryArgs = append(queryArgs, row.Content)

	if row.Bool.Valid {
		query += ", bool = ?"
		queryArgs = append(queryArgs, row.Bool)
	}

	if len(row.Fields) > 0 {
		fieldJSON, err := json.Marshal(row.Fields)
		if err != nil {
			return fmt.Errorf("invalid json: %w", err)
		}

		query += ", fields_json = json_patch(IFNULL(fields_json, '{}'), ?)"
		queryArgs = append(queryArgs, fieldJSON)
	}

	query += " WHERE namespace = ? AND kind = ? AND id = ?"
	queryArgs = append(queryArgs, row.Namespace, row.Kind, row.ID)

	res, err := dbs.db.ExecContext(ctx, query, queryArgs...)
	if err != nil {
		return err
	}

	n, err := res.RowsAffected()
	if err != nil {
		return err
	}

	if n != 1 {
		return fmt.Errorf("expected %d changes, but %d changes happened", 1, n)
	}

	return nil
}

func tagsFromString(s string) []string {
	var tags []string
	parts := strings.SplitSeq(s, " ")
	for part := range parts {
		if len(part) > 0 && part[0] == '#' {
			if tags == nil {
				tags = make([]string, 0, 5)
			}
			tags = append(tags, part)
		}
	}
	return tags
}

func (dbs *dbStorage) Delete(ctx context.Context, namespace string, id int64) error {
	res, err := dbs.db.ExecContext(ctx, "DELETE FROM things_v2 where namespace = ? AND id = ?", namespace, id)
	if err != nil {
		return err
	}

	n, err := res.RowsAffected()
	if err != nil {
		return err
	}

	if n != 1 {
		return fmt.Errorf("expected %d changes, but %d changes happened", 1, n)
	}

	return nil
}

type Row struct {
	Metadata

	Summary string          `json:"summary"`
	Content sql.NullString  `json:"content"`
	Ref     sql.NullString  `json:"ref"`
	Number  sql.NullInt64   `json:"number"`
	Float   sql.NullFloat64 `json:"float"`
	Bool    sql.NullBool    `json:"bool"`
	Time    sql.NullTime    `json:"time"`

	Fields map[string]any `json:"fields"`

	NoGuessTags bool `json:"-"`
}

func (dbr *dbRows) Scan(row *Row) error {
	var fieldsRaw any
	var tags string
	var dateCreated int64
	var dateModified int64
	var timeValue sql.NullInt64
	err := dbr.rows.Scan(&row.Namespace, &row.Kind, &row.ID, &row.Summary, &row.Content, &row.Ref, &row.Number, &row.Float, &row.Bool, &timeValue, &fieldsRaw, &tags, &dateCreated, &dateModified)
	if err != nil {
		return err
	}

	row.DateCreated = time.Unix(dateCreated, 0).UTC()
	row.DateModified = time.Unix(dateModified, 0).UTC()

	if timeValue.Valid {
		row.Time.Time = time.Unix(timeValue.Int64, 0).UTC()
		row.Time.Valid = true
	}

	row.Tags = strings.Split(tags, ",")
	if fieldsRaw != nil {
		fields, ok := fieldsRaw.(string)
		if !ok {
			return fmt.Errorf("invalid 'fields': %#v (expected []byte)", fieldsRaw)
		}

		err = json.Unmarshal([]byte(fields), &row.Fields)
		if err != nil {
			return fmt.Errorf("invalid 'fields': could not parse json: %w", err)
		}
	}

	return nil
}
