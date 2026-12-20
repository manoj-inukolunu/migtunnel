package db

import (
	"bytes"
	"compress/gzip"
	"database/sql"
	_ "embed"
	"golang/migtunnel-client/data"
	"io"
	"log"
	_ "modernc.org/sqlite"
)

//go:embed tables.sql
var sqlFile []byte

type LocalDb struct {
	FilePath string
	db       *sql.DB
}

func NewLocalDb(file string) LocalDb {
	var d *sql.DB
	var err error
	if file == "" {
		d, err = sql.Open("sqlite", ":memory:")
	} else {
		log.Println("Saving all requests to file ", file)
		d, err = sql.Open("sqlite", file)
	}
	if err != nil {
		log.Fatal("Could not open database ", err)
	}

	_, sqlExecErr := d.Exec(string(sqlFile))
	if sqlExecErr != nil {
		log.Fatal("Could not create tables", sqlExecErr.Error())
	}
	return LocalDb{
		FilePath: file,
		db:       d,
	}
}

func (d *LocalDb) Get(id int64) (data.TunnelData, error) {
	row := d.db.QueryRow("select ID,TUNNEL_ID,REQUEST_DATA,RESPONSE_DATA,LOCAL_PORT from ALL_REQUESTS where id=?", id)
	var tunnelData data.TunnelData
	var requestData []byte
	var responseData []byte
	err := row.Scan(
		&tunnelData.Id,
		&tunnelData.TunnelId,
		&requestData,
		&responseData,
		&tunnelData.LocalPort,
	)
	if err != nil {
		return data.TunnelData{}, err
	}
	if tunnelData.RequestData, err = uncompress(requestData); err != nil {
		return data.TunnelData{}, err
	}
	if tunnelData.ResponseData, err = uncompress(responseData); err != nil {
		return data.TunnelData{}, err
	}
	return tunnelData, nil
}

func (d *LocalDb) ListWithoutData(start int64, limit int) ([]data.TunnelData, error) {
	results, err := d.db.Query("select ID,TUNNEL_ID from ALL_REQUESTS where id>? ORDER BY ID DESC limit ? ", start, limit)
	if err != nil {
		return nil, err
	}
	defer results.Close()
	var rows []data.TunnelData
	for results.Next() {
		var temp data.TunnelData
		if err := results.Scan(&temp.Id, &temp.TunnelId); err != nil {
			return nil, err
		}
		rows = append(rows, temp)
	}
	return rows, results.Err()

}

func uncompress(in []byte) ([]byte, error) {
	buf := bytes.NewBuffer(in)
	reader, err := gzip.NewReader(buf)
	if err != nil {
		return nil, err
	}
	return io.ReadAll(reader)
}

func compress(in []byte) ([]byte, error) {
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	if _, err := gz.Write(in); err != nil {
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func (d *LocalDb) Save(t data.TunnelData) error {
	reqData, err := compress(t.RequestData)
	if err != nil {
		log.Println("Could not compress request Data", err.Error())
		return err
	}
	respData, err := compress(t.ResponseData)
	if err != nil {
		log.Println("Could not compress response Data", err.Error())
		return err
	}
	_, err = d.db.Exec("INSERT INTO ALL_REQUESTS VALUES (?,?,?,?,?,?,?) ",
		t.Id, t.TunnelId, t.IsReplay, reqData, respData, t.LocalPort, "")
	if err != nil {
		log.Println("Cloud not save tunnelData into database ", err.Error())
		return err
	}
	return nil
}
