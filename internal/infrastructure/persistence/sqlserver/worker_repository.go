package sqlserver

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"parser-engine/internal/application/port"
)

type WorkerRepository struct{ DB *sql.DB }

func NewWorkerRepository(db *sql.DB) *WorkerRepository { return &WorkerRepository{DB: db} }

func (r *WorkerRepository) FindPendingActivities(ctx context.Context, modul, subModul, entity string) ([]port.PendingActivity, error) {
	rows, err := r.DB.QueryContext(ctx, `
		SELECT No, DataDate, Modul, COALESCE(SubModul, N''), Entity
		FROM LogActivity.dbo.LogActivity WITH (READPAST)
		WHERE Modul = @p1
		  AND (@p2 = N'' OR SubModul = @p2)
		  AND Entity = @p3
		  AND FlagDone IS NULL
		ORDER BY No
	`, modul, subModul, entity)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var pending []port.PendingActivity
	for rows.Next() {
		var a port.PendingActivity
		if err := rows.Scan(&a.No, &a.DataDate, &a.Modul, &a.SubModul, &a.Entity); err != nil {
			return nil, err
		}
		pending = append(pending, a)
	}
	return pending, rows.Err()
}

func (r *WorkerRepository) LoadJobConfig(ctx context.Context, modul, subModul, entity string) (*port.LocalJobConfig, error) {
	var result port.LocalJobConfig
	var matches int
	err := r.DB.QueryRowContext(ctx, `
		SELECT TOP (1)
			COUNT(*) OVER(), ppf.IDFitur,
			COALESCE(ppf.LocalPath, N''),
			COALESCE(ppf.Filename, N''),
			COALESCE(ppf.TableDestination, N''),
			COALESCE(ppf.FieldFilename, N''),
			COALESCE(ppf.FieldFiledate, N''),
			COALESCE(ppf.LogActivityFilenameDateAdd, 0),
			COALESCE(ppf.IsFixedCol, 0),
			COALESCE(ppf.HeaderRowSkip, 0),
			COALESCE(ppf.FooterRowSkip, 0),
			COALESCE(ppf.TextQualifier, N''),
			pr.rule_id,
			pr.has_header,
			pr.delimiter,
			COALESCE(pr.body_prefix, N''),
			pr.data_start_index,
			pr.is_active
		FROM DataSourceDistributor.dbo.ParamParseFile ppf
		INNER JOIN ATMAlto.dbo.parse_rule pr
			ON ppf.LogActivityModul = pr.Modul
			AND ppf.LogActivitySubModul = pr.SubModul
			AND ppf.LogActivityEntity = pr.Entity
		WHERE ppf.LogActivityModul = @p1
		  AND ppf.LogActivitySubModul = @p2
		  AND ppf.LogActivityEntity = @p3
		  AND ppf.isActive = 1
		  AND pr.is_active = 1
		ORDER BY ppf.ID
	`, modul, subModul, entity).Scan(
		&matches, &result.FeatureID,
		&result.LocalPath,
		&result.Filename,
		&result.TableDestination,
		&result.FieldFilename,
		&result.FieldFiledate,
		&result.FilenameDateAdd,
		&result.IsFixedCol,
		&result.HeaderRowSkip,
		&result.FooterRowSkip,
		&result.TextQualifier,
		&result.Rule.ID,
		&result.Rule.HasHeader,
		&result.Rule.Delimiter,
		&result.Rule.BodyPrefix,
		&result.Rule.DataStartIndex,
		&result.Rule.Active,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("no active ParamParseFile and parse_rule match for %s/%s/%s", modul, subModul, entity)
	}
	if err != nil {
		return nil, err
	}
	if matches != 1 {
		return nil, fmt.Errorf("ambiguous configuration: %d active ParamParseFile/parse_rule matches for %s/%s/%s", matches, modul, subModul, entity)
	}
	return &result, nil
}

func (r *WorkerRepository) MarkActivityDone(ctx context.Context, activityNo int64) error {
	result, err := r.DB.ExecContext(ctx, `
		UPDATE LogActivity.dbo.LogActivity
		SET FlagDone = 1
		WHERE No = @p1
		  AND FlagDone IS NULL
	`, activityNo)
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows != 1 {
		return fmt.Errorf("pending LogActivity %d was not updated", activityNo)
	}
	return nil
}
