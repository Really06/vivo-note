package fakevivo

import (
	"context"
	"slices"

	"vivonote/internal/vivo"
)

var _ vivo.Historian = (*Server)(nil)

func (s *Server) History(ctx context.Context, guid string) ([]vivo.Version, error) {
	if err := s.begin(ctx, "history", guid); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := slices.Clone(s.Versions[guid])
	for i := range out {
		out[i].Content = ""
	}
	return out, nil
}

func (s *Server) HistoryDetail(ctx context.Context, version string) (*vivo.Version, error) {
	if err := s.begin(ctx, "historyDetail", version); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, l := range s.Versions {
		for _, v := range l {
			if v.GUID == version {
				return &v, nil
			}
		}
	}
	return nil, &vivo.APIError{Path: "fake", Code: 20000}
}

// ReportVersion 与真实服务一致：不改序号，重复的 guid 报错，只留最新 10 个。
func (s *Server) ReportVersion(ctx context.Context, _ int64, guid string, v vivo.Version) error {
	if err := s.begin(ctx, "report", guid); err != nil {
		return err
	}
	s.mu.Lock()
	l := s.Versions[guid]
	dup := slices.ContainsFunc(l, func(x vivo.Version) bool { return x.GUID == v.GUID })
	if !dup {
		v.ContentMD5 = v.Sum()
		l = append(l, v)
		slices.SortStableFunc(l, func(a, b vivo.Version) int { return int(b.VersionTime - a.VersionTime) })
		s.Versions[guid] = l[:min(len(l), 10)]
	}
	s.mu.Unlock()
	if dup {
		return &vivo.APIError{Path: "fake", Code: vivo.CodeDuplicateVersion}
	}
	return s.after("report", guid)
}
