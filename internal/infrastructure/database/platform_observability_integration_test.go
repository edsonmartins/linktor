//go:build integration

package database

import (
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/require"
)

func TestPlatformObservability(t *testing.T) {
	ctx, db := t.Context(), platformDB(t, 23)
	r := NewObservabilityRepository(db)
	exec := func(q string, args ...any) {
		t.Helper()
		_, err := db.Pool.Exec(ctx, q, args...)
		require.NoError(t, err)
	}
	var ids, channels [2]string
	for i := range ids {
		conv := seedConversation(t, ctx, db)
		require.NoError(t, db.Pool.QueryRow(ctx, `UPDATE conversations SET
			first_reply_at=created_at+make_interval(secs=>$2::int)
			WHERE id=$1 RETURNING tenant_id,channel_id`, conv, 1+2*i).Scan(&ids[i], &channels[i]))
		exec(`INSERT INTO messages(conversation_id,sender_type,content) VALUES ($1,'contact','ok')`, conv)
		exec(`INSERT INTO message_logs(tenant_id,channel_id,level,source,message,created_at)
			VALUES ($1,$2,'error','system','new',now()-interval '1 minute'),
			       ($1,$2,'info','channel','old',now()-interval '40 days')`, ids[i], channels[i])
	}
	for _, tc := range []struct {
		scope  string
		n, avg int64
	}{
		{"", 2, 2000},
		{ids[0], 1, 1000},
		{ids[1], 1, 3000},
	} {
		t.Run("scope-"+tc.scope, func(t *testing.T) {
			f := entity.MessageLogFilter{TenantID: tc.scope, StartDate: time.Now().Add(-time.Hour),
				EndDate: time.Now().Add(time.Hour), Limit: 1}
			logs, err := r.GetLogs(ctx, f)
			require.NoError(t, err)
			require.Equal(t, tc.n, logs.Total)
			require.Len(t, logs.Logs, 1)
			require.Equal(t, tc.n > 1, logs.HasMore)
			if tc.scope != "" {
				require.Equal(t, tc.scope, logs.Logs[0].TenantID)
			}
			f.ChannelID, f.Level, f.Source = channels[0], "error", "system"
			filtered, err := r.GetLogs(ctx, f)
			require.NoError(t, err)
			require.Equal(t, tc.scope != ids[1], filtered.Total == 1)
			f.Offset = 1
			page, err := r.GetLogs(ctx, f)
			require.NoError(t, err)
			require.Empty(t, page.Logs)
			s, err := r.GetSystemStats(ctx, entity.StatsFilter{TenantID: tc.scope, Period: entity.StatsPeriodHour})
			require.NoError(t, err)
			require.Equal(t, tc.n, s.Messages.Total)
			var hourly int64
			for _, h := range s.Messages.PerHour {
				hourly += h.Count
			}
			require.Equal(t, tc.n, hourly)
			require.Len(t, s.Messages.ByChannel, int(tc.n))
			require.EqualValues(t, tc.n, s.Channels.Total)
			require.Equal(t, tc.n, s.Conversations.Active)
			require.Equal(t, tc.avg, s.ResponseTime.AvgMs)
			require.GreaterOrEqual(t, s.ResponseTime.P95Ms, tc.avg)
			require.GreaterOrEqual(t, s.ResponseTime.P99Ms, s.ResponseTime.P95Ms)
			require.Equal(t, tc.n, s.Errors.LastHour)
			require.Equal(t, tc.n, s.Errors.Last24h)
			require.Equal(t, []entity.SourceErrorCount{{Source: "system", Count: tc.n}}, s.Errors.BySource)
			t.Logf("messages=%d errors=%d avg_ms=%d", s.Messages.Total, s.Errors.LastHour, s.ResponseTime.AvgMs)
		})
	}
	n, err := r.CleanupOldLogs(ctx, ids[0], 30)
	require.NoError(t, err)
	require.EqualValues(t, 1, n)
	var remaining string
	require.NoError(t, db.Pool.QueryRow(ctx, `SELECT tenant_id FROM message_logs WHERE message='old'`).Scan(&remaining))
	require.Equal(t, ids[1], remaining)
	exec(`INSERT INTO message_logs(tenant_id,level,source,message,created_at)
	      VALUES ($1,'info','channel','old',now()-interval '40 days')`, ids[0])
	n, err = r.CleanupOldLogs(ctx, "", 30)
	require.NoError(t, err)
	require.EqualValues(t, 2, n)
	var recent int
	require.NoError(t, db.Pool.QueryRow(ctx, `SELECT count(DISTINCT tenant_id) FROM message_logs WHERE message='new'`).Scan(&recent))
	require.Equal(t, 2, recent)
}
