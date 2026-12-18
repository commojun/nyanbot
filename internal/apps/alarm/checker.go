package alarm

import (
	"fmt"
	"log"
	"strconv"
	"time"

	"github.com/commojun/nyanbot/internal/masterdata/table"
)

func Check(alm *table.Alarm, now time.Time, baseMinuteDuration int) (bool, error) {
	// 意図的に Day/7+1 (7日→2, 14日→3 ...) で計算している。GAS 版 (nyanbot-gas) と同じ式。
	// 暦どおりの「第n週」ではないが、前日に判定すると「翌日が第何週か」と一致するため、
	// 「火曜23時に、明日は第二水曜日！」のような前日通知が week_num 1つで書ける。
	// 逆に当日通知 (「今日は第二水曜日」) は 7/14/21/28日にずれるので注意。
	weekNum := now.Day()/7 + 1

	// year は後から追加した列なので、未設定(空)の既存行は "*" として扱う
	year := alm.Year
	if year == "" {
		year = "*"
	}

	labels := []string{"year", "month", "week_num", "day_of_week", "day_of_month", "hour"}
	figs := []string{year, alm.Month, alm.WeekNum, alm.DayOfWeek, alm.DayOfMonth, alm.Hour}
	comparison := []int{now.Year(), int(now.Month()), weekNum, int(now.Weekday()), now.Day(), now.Hour()}

	for i, fig := range figs {
		if fig == "*" {
			continue
		}
		fignum, err := strconv.Atoi(fig)
		if err != nil {
			return false, fmt.Errorf("alarm ID:%s invalid %s %q: %w", alm.ID, labels[i], fig, err)
		}
		if fignum != comparison[i] {
			log.Printf("[ID:%s] false because the %s %d doesn't match %d \n", alm.ID, labels[i], fignum, comparison[i])
			return false, nil
		}
	}

	if alm.Minute != "*" {
		fignum, err := strconv.Atoi(alm.Minute)
		if err != nil {
			return false, fmt.Errorf("alarm ID:%s invalid minute %q: %w", alm.ID, alm.Minute, err)
		}

		d := baseMinuteDuration
		m1 := now.Minute()
		m2 := now.Add(time.Duration(-d) * time.Minute).Minute()
		// 過去d分間を見て当てはまらなかったらfalse
		if (fignum <= (m1-d) || m1 < fignum) &&
			(fignum <= m2 || (m2+d) < fignum) {
			log.Printf("[ID:%s] false because the minute %d doesn't match ( %d < x <= %d ) \n", alm.ID, fignum, m2, m1)
			return false, nil
		}
	}

	log.Printf("[ID:%s] true room:%s", alm.ID, alm.RoomKey)
	return true, nil
}
