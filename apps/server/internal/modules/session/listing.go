package session

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// Index loads only the fields needed for live lifecycle counts, filtering,
// and sorting. Full session rows are read only for the selected page.
func (m *Manager) Index(ctx context.Context, owner uuid.UUID, projectID string) ([]Session, error) {
	q := m.db.WithContext(ctx).Table("project_sessions s").
		Select("s.id,s.owner_id,s.project_id,s.status,s.title,s.created_at,s.updated_at,s.starred_at,s.pr_number,s.pr_state").
		Joins("JOIN projects p ON s.project_id=p.id AND p.deleted_at IS NULL").
		Where("s.owner_id=?", owner.String())
	if projectID != "" {
		q = q.Where("s.project_id=?", projectID)
	}
	var rows []sessionRecord
	if err := q.Scan(&rows).Error; err != nil {
		return nil, err
	}
	result := make([]Session, 0, len(rows))
	for _, row := range rows {
		s, err := row.toSession()
		if err != nil {
			return nil, err
		}
		result = append(result, *s)
	}
	return result, nil
}

func (m *Manager) PageDetails(ctx context.Context, owner uuid.UUID, ids []string) (map[string]Session, error) {
	var rows []sessionRecord
	err := m.db.WithContext(ctx).Table("project_sessions s").Select("s.*").
		Joins("JOIN projects p ON s.project_id=p.id AND p.deleted_at IS NULL").
		Where("s.owner_id=? AND s.id IN ?", owner.String(), ids).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make(map[string]Session, len(rows))
	for _, row := range rows {
		s, err := row.toSession()
		if err != nil {
			return nil, err
		}
		out[s.ID] = *s
	}
	return out, nil
}

type ProjectActivity struct {
	Count int
	Last  time.Time
}

func (m *Manager) ProjectActivity(ctx context.Context, owner uuid.UUID, projectID string) (map[string]ProjectActivity, error) {
	q := m.db.WithContext(ctx).Model(&sessionRecord{}).Where("owner_id=?", owner.String())
	if projectID != "" {
		q = q.Where("project_id=?", projectID)
	}
	// Normalize variable-width UTC fractional seconds before taking MAX.
	var rows []struct {
		ProjectID string
		Count     int
		Last      string
	}
	err := q.Select("project_id,count(*) AS count,max(substr(updated_at,1,19)||'.'||substr(rtrim(substr(updated_at,21),'Z')||'000000000',1,9)||'Z') AS last").Group("project_id").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make(map[string]ProjectActivity, len(rows))
	for _, row := range rows {
		last, err := time.Parse(time.RFC3339Nano, row.Last)
		if err != nil {
			return nil, err
		}
		out[row.ProjectID] = ProjectActivity{Count: row.Count, Last: last}
	}
	return out, nil
}
