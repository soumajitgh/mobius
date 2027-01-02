package project

import (
	"context"

	"gorm.io/gorm"
)

// Index keeps large setup instructions and descriptions out of list scans.
func (m *manager) Index(ctx context.Context, starred string) ([]Project, error) {
	q := m.store.db.WithContext(ctx).Model(&projectRecord{}).Where("deleted_at IS NULL")
	if starred != "" {
		q = q.Where("(starred_at <> '') = ?", starred == "true")
	}
	return projectRows(q.Select("id,name,starred_at,created_at,updated_at"))
}

func (m *manager) PageDetails(ctx context.Context, ids []string) (map[string]Project, error) {
	list, err := projectRows(m.store.db.WithContext(ctx).Where("deleted_at IS NULL AND id IN ?", ids))
	if err != nil {
		return nil, err
	}
	out := make(map[string]Project, len(list))
	for _, p := range list {
		out[p.ID] = p
	}
	return out, nil
}

func projectRows(q *gorm.DB) ([]Project, error) {
	var rows []projectRecord
	if err := q.Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]Project, 0, len(rows))
	for _, row := range rows {
		p, err := row.toProject()
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, nil
}
