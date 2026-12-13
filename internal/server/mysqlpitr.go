package server

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/tayfunerbilen/servera/internal/model"
	"github.com/tayfunerbilen/servera/internal/offsite"
	"github.com/tayfunerbilen/servera/internal/protocol"
)

// Point-in-time recovery for MySQL and MariaDB (ADR 0036): the binary log is copied out every
// minute, and a restore replays it on a new database from the newest dump before the target.

func binlogArchive(serviceID, envID uuid.UUID) string {
	return fmt.Sprintf("binlog/%s/%s", envID, serviceID)
}

func binlogNumber(name string) int64 {
	n, _ := strconv.ParseInt(name[strings.LastIndexByte(name, '.')+1:], 10, 64)
	return n
}

// shipBinlogs copies every running MySQL or MariaDB database's newest binary log files out.
func (s *Server) shipBinlogs(ctx context.Context, target *offsite.Target) {
	rows, err := s.store.db.Query(ctx, `SELECT d.id, d.service_id, d.environment_id, d.node_id, sv.slug FROM deployments d
		JOIN services sv ON sv.id = d.service_id AND sv.deleted_at IS NULL AND sv.standby_of IS NULL
		WHERE d.status = 'active' AND sv.template IN ('mysql', 'mariadb') AND d.node_id IS NOT NULL`)
	if err != nil {
		return
	}
	type db struct {
		dep, svc, env, node uuid.UUID
		slug                string
	}
	var list []db
	for rows.Next() {
		var x db
		if rows.Scan(&x.dep, &x.svc, &x.env, &x.node, &x.slug) == nil {
			list = append(list, x)
		}
	}
	rows.Close()
	for _, x := range list {
		if !s.hub.Online(x.node) {
			continue
		}
		_, _ = s.shipBinlogsOf(ctx, x.svc, x.env, x.node, workloadName(x.slug, x.dep, 0), target, false)
	}
}

// shipBinlogsOf ships one database's log; flush rotates it first whatever its size.
func (s *Server) shipBinlogsOf(ctx context.Context, svc, env, node uuid.UUID, container string, target *offsite.Target, flush bool) (bool, error) {
	var last string
	var fresh int64
	_ = s.store.db.QueryRow(ctx, `SELECT last_file, fresh_size FROM binlog_shipping WHERE service_id=$1 AND environment_id=$2`, svc, env).Scan(&last, &fresh)
	req := protocol.BinlogShipRequest{Container: container, ArchiveDir: binlogArchive(svc, env), LastFile: last, FreshSize: fresh, Flush: flush}
	if target != nil {
		req.Offsite, req.OffsitePrefix = target, binlogArchive(svc, env)
	}
	cctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	var res protocol.BinlogShipResult
	err := s.hub.RequestOK(cctx, node, protocol.RequestBinlogShip, req, nil, &res)
	if err != nil && strings.Contains(err.Error(), "unknown request kind") {
		return false, nil // an older agent: nothing to ship until it is upgraded
	}
	for _, f := range res.Files {
		status := ""
		if f.OffsiteKey != "" {
			status = "uploaded"
			if f.OffsiteError != "" {
				status = "failed"
			}
		}
		_, _ = s.store.db.Exec(ctx, `INSERT INTO binlog_files (service_id, environment_id, name, node_id, location, size_bytes, sha256, first_at, last_at, offsite_key, offsite_status)
			VALUES ($1,$2,$3,$4,$5,$6,$7,to_timestamp(nullif($8,0)),to_timestamp(nullif($9,0)),$10,$11)
			ON CONFLICT (service_id, environment_id, name) DO UPDATE SET node_id=$4, location=$5, size_bytes=$6, sha256=$7,
				first_at=to_timestamp(nullif($8,0)), last_at=to_timestamp(nullif($9,0)), offsite_key=$10, offsite_status=$11`,
			svc, env, f.Name, node, f.Location, f.SizeBytes, f.SHA256, f.FirstAt, f.LastAt, f.OffsiteKey, status)
		last = f.Name
	}
	msg := res.Error
	if err != nil {
		msg = err.Error()
	}
	_, _ = s.store.db.Exec(ctx, `INSERT INTO binlog_shipping (service_id, environment_id, enabled, last_file, fresh_size, shipped_at, error)
		VALUES ($1,$2,$3,$4,$5,CASE WHEN $6 THEN now() END,$7)
		ON CONFLICT (service_id, environment_id) DO UPDATE SET enabled=$3, last_file=$4,
			fresh_size=CASE WHEN $5 > 0 THEN $5 ELSE binlog_shipping.fresh_size END,
			shipped_at=CASE WHEN $6 THEN now() ELSE binlog_shipping.shipped_at END, error=$7`,
		svc, env, res.Enabled, last, res.FreshSize, err == nil && res.Error == "", msg)
	if err != nil {
		return res.Enabled, err
	}
	if res.Error != "" {
		return res.Enabled, errors.New(res.Error)
	}
	return res.Enabled, nil
}

// pruneBinlogs removes copied log files older than the oldest dump they could be replayed from.
func (s *Server) pruneBinlogs(ctx context.Context) {
	rows, err := s.store.db.Query(ctx, `SELECT f.service_id, f.environment_id, f.name, f.node_id, f.location, f.offsite_key FROM binlog_files f
		WHERE f.created_at < now() - interval '1 hour' AND NOT EXISTS (
			SELECT 1 FROM backups b WHERE b.service_id = f.service_id AND b.environment_id = f.environment_id
				AND b.status = 'succeeded' AND b.binlog_file <> ''
				AND split_part(b.binlog_file, '.', 2)::bigint <= split_part(f.name, '.', 2)::bigint)`)
	if err != nil {
		return
	}
	type file struct {
		svc, env       uuid.UUID
		name, loc, key string
		node           *uuid.UUID
	}
	var list []file
	for rows.Next() {
		var f file
		if rows.Scan(&f.svc, &f.env, &f.name, &f.node, &f.loc, &f.key) == nil {
			list = append(list, f)
		}
	}
	rows.Close()
	target, _ := s.backupTarget(ctx)
	for _, f := range list {
		if f.node == nil || !s.hub.Online(*f.node) {
			continue
		}
		req := protocol.DeleteBackupRequest{Location: f.loc}
		if target != nil && f.key != "" {
			req.Offsite, req.OffsiteKey = target, f.key
		}
		if err := s.hub.RequestOK(ctx, *f.node, protocol.RequestDeleteBackup, req, nil, nil); err != nil {
			continue
		}
		_, _ = s.store.db.Exec(ctx, `DELETE FROM binlog_files WHERE service_id=$1 AND environment_id=$2 AND name=$3`, f.svc, f.env, f.name)
	}
}

// MySQLRecovery is how far back a MySQL or MariaDB database can be restored.
type MySQLRecovery struct {
	Enabled  bool       `json:"enabled"` // its binary log is on and copied
	Earliest *time.Time `json:"earliest"`
	Latest   *time.Time `json:"latest"` // the last event copied out
	// ShippedAt is when the log was last copied (with or without new changes).
	ShippedAt *time.Time `json:"shippedAt"`
	Error     string     `json:"error,omitempty"`
}

func (s *Server) mysqlRecovery(ctx context.Context, svc, env uuid.UUID) MySQLRecovery {
	var r MySQLRecovery
	_ = s.store.db.QueryRow(ctx, `SELECT enabled, error, shipped_at FROM binlog_shipping WHERE service_id=$1 AND environment_id=$2`, svc, env).Scan(&r.Enabled, &r.Error, &r.ShippedAt)
	_ = s.store.db.QueryRow(ctx, `SELECT min(created_at) FROM backups WHERE service_id=$1 AND environment_id=$2
		AND status='succeeded' AND binlog_file <> ''`, svc, env).Scan(&r.Earliest)
	_ = s.store.db.QueryRow(ctx, `SELECT max(last_at) FROM binlog_files WHERE service_id=$1 AND environment_id=$2`, svc, env).Scan(&r.Latest)
	return r
}

// mysqlPointInTimeRestore creates a new database whose data is the source's as it was at target.
// The source is never modified.
func (s *Server) mysqlPointInTimeRestore(ctx context.Context, src Service, envID uuid.UUID, target time.Time, by *uuid.UUID) (Service, error) {
	if target.After(time.Now()) {
		return Service{}, validationError{errors.New("the target time is in the future")}
	}
	offTarget, _ := s.backupTarget(ctx)
	srcDep, srcErr := s.store.ActiveDeployment(ctx, src.ID, envID)
	running := srcErr == nil && srcDep.NodeID != nil && s.hub.Online(*srcDep.NodeID)
	if running {
		// The newest writes leave the database first, so a target a minute ago is reachable.
		enabled, err := s.shipBinlogsOf(ctx, src.ID, envID, *srcDep.NodeID, workloadName(src.Slug, srcDep.ID, 0), offTarget, true)
		if !enabled {
			return Service{}, validationError{errors.New("the binary log of this database is off: turn on point-in-time recovery first")}
		}
		if err != nil {
			return Service{}, fmt.Errorf("copy the newest binary log: %w", err)
		}
	}
	var baseID uuid.UUID
	var baseFile string
	var basePos int64
	if err := s.store.db.QueryRow(ctx, `SELECT id, binlog_file, binlog_pos FROM backups WHERE service_id=$1 AND environment_id=$2
		AND status='succeeded' AND kind='logical' AND binlog_file <> '' AND created_at <= $3 ORDER BY created_at DESC LIMIT 1`,
		src.ID, envID, target).Scan(&baseID, &baseFile, &basePos); err != nil {
		return Service{}, validationError{errors.New("no backup with a binary log position exists before that time: take a backup (Back Up Now) and choose a later time")}
	}
	base, err := s.store.GetBackup(ctx, baseID)
	if err != nil {
		return Service{}, err
	}
	type file struct {
		name, loc, sha, key, status string
		node                        *uuid.UUID
		last                        *time.Time
	}
	rows, err := s.store.db.Query(ctx, `SELECT name, location, sha256, offsite_key, offsite_status, node_id, last_at FROM binlog_files
		WHERE service_id=$1 AND environment_id=$2 ORDER BY split_part(name, '.', 2)::bigint`, src.ID, envID)
	if err != nil {
		return Service{}, err
	}
	var files []file
	for rows.Next() {
		var f file
		if rows.Scan(&f.name, &f.loc, &f.sha, &f.key, &f.status, &f.node, &f.last) == nil && binlogNumber(f.name) >= binlogNumber(baseFile) {
			files = append(files, f)
		}
	}
	rows.Close()
	if len(files) == 0 || files[0].name != baseFile {
		return Service{}, validationError{fmt.Errorf("the binary log from the backup's position (%s) was not copied: it may have been removed from the database before it could be", baseFile)}
	}
	for i := 1; i < len(files); i++ {
		if binlogNumber(files[i].name) != binlogNumber(files[i-1].name)+1 {
			return Service{}, validationError{fmt.Errorf("a binary log file is missing after %s: the time cannot be reached", files[i-1].name)}
		}
	}
	if last := files[len(files)-1].last; !running && last != nil && target.After(last.Add(time.Minute)) {
		return Service{}, validationError{fmt.Errorf("the copied binary log reaches %s (UTC): choose a time before it", last.UTC().Format("2006-01-02 15:04:05"))}
	}

	// The new database: the source's image, settings and variables, on the source's server.
	tpl, _ := templateByKey(src.Template)
	inst, err := s.store.GetInstance(ctx, src.ID, envID)
	if err != nil {
		return Service{}, err
	}
	cfg := inst.Config
	if running && srcDep.Image != "" {
		cfg.Source = model.SourceConfig{Type: model.SourceImage, Image: srcDep.Image}
	}
	vars, err := s.store.ListVariables(ctx, envID, &src.ID, false)
	if err != nil {
		return Service{}, err
	}
	name := fmt.Sprintf("%s (restored %s)", src.Name, target.UTC().Format("2006-01-02 15:04:05"))
	if len(name) > 64 {
		name = name[:64]
	}
	nsv, err := s.store.CreateService(ctx, NewService{ProjectID: src.ProjectID, Name: name, Kind: "database", Template: src.Template,
		Icon: src.Icon, Config: cfg, VolumeMount: tpl.MountPath})
	if err != nil {
		return Service{}, err
	}
	s.announceService(ctx)
	values := map[string]string{}
	for _, v := range vars {
		values[v.Key] = strings.ReplaceAll(v.Value, "${{"+src.Slug+".", "${{"+nsv.Slug+".")
	}
	if err := s.store.UpsertVariables(ctx, src.ProjectID, envID, &nsv.ID, values, nil); err != nil {
		return nsv, err
	}
	if running {
		_ = s.store.SetInstanceNode(ctx, nsv.ID, envID, *srcDep.NodeID)
	}
	dep, err := s.enqueueDeployment(ctx, nsv.ID, envID, "restore", by)
	if err != nil {
		return nsv, err
	}
	// Wait for it to run: the dump and the log are applied by its own server.
	if err := s.waitDeployment(ctx, dep.ID, 10*time.Minute); err != nil {
		return nsv, fmt.Errorf("the restored database did not start: %w", err)
	}
	active, err := s.store.GetDeployment(ctx, dep.ID)
	if err != nil || active.NodeID == nil {
		return nsv, errors.New("the restored database has no running deployment")
	}
	env, err := s.store.DeploymentEnv(ctx, active.ID)
	if err != nil {
		return nsv, err
	}
	identity, _, _ := s.backupIdentity(ctx)
	ref := func(key, status string) *protocol.OffsiteRef {
		if offTarget == nil || key == "" || status != "uploaded" {
			return nil
		}
		return &protocol.OffsiteRef{Target: *offTarget, Key: key, Identity: identity}
	}
	req := protocol.BinlogReplayRequest{
		Container: workloadName(nsv.Slug, active.ID, 0), MariaDB: src.Template == "mariadb", StartPos: basePos, Target: target.Unix(),
		Base: protocol.RestoreRequest{BackupID: base.ID.String(), Engine: "mysql", Container: workloadName(nsv.Slug, active.ID, 0), Env: env,
			Location: base.Location, SHA256: base.SHA256, Offsite: s.offsiteRef(ctx, base)},
	}
	if base.NodeID != nil && *base.NodeID != *active.NodeID {
		req.Base.Location = "" // that file is on another server
	}
	for _, f := range files {
		r := protocol.BinlogRef{Name: f.name, Location: f.loc, SHA256: f.sha, Offsite: ref(f.key, f.status)}
		if f.node == nil || *f.node != *active.NodeID {
			r.Location = ""
			if r.Offsite == nil {
				return nsv, fmt.Errorf("%s is on another server and has no off-site copy", f.name)
			}
		}
		req.Files = append(req.Files, r)
	}
	cctx, cancel := context.WithTimeout(ctx, 3*time.Hour)
	defer cancel()
	var res protocol.BinlogReplayResult
	if err := s.hub.RequestOK(cctx, *active.NodeID, protocol.RequestBinlogReplay, req, nil, &res); err != nil {
		return nsv, fmt.Errorf("replay the binary log: %w", err)
	}
	s.log.Info("mysql point-in-time recovery", "source", src.ID, "service", nsv.ID, "target", target.UTC(), "stop", res.StopFile, "pos", res.StopPos)
	return nsv, nil
}

// enableMariaDBBinlog stages MariaDB's start command with its binary log on (ADR 0036).
func (s *Server) enableMariaDBBinlog(ctx context.Context, svc Service, envID uuid.UUID) (string, error) {
	if svc.Template != "mariadb" {
		return "", validationError{errors.New("MySQL writes its binary log already")}
	}
	inst, err := s.store.GetInstance(ctx, svc.ID, envID)
	if err != nil {
		return "", err
	}
	if strings.Contains(inst.Config.Deploy.StartCommand, "--log-bin") {
		return "pending-deploy", nil
	}
	if inst.Config.Deploy.StartCommand != "" {
		return "", validationError{errors.New("this database has its own start command: add --log-bin=binlog --server-id=1 --binlog-format=ROW to it (Settings → Deploy)")}
	}
	cfg := inst.Config
	cfg.Deploy.StartCommand = mariadbBinlogCommand
	if err := s.store.UpdateInstanceConfig(ctx, svc.ID, envID, cfg); err != nil {
		return "", err
	}
	return "pending-deploy", nil
}
