package alarm

import (
	"fmt"
	"log"
	"strconv"
	"time"

	"github.com/commojun/nyanbot/internal/masterdata/table"
)

func Check(alm *table.Alarm, now time.Time, baseMinuteDuration int) (bool, error) {
	// 日付の条件は予定日、時刻の条件は通知する現在時刻で判定する。
	eventDate := now
	if alm.DaysBefore != "" {
		days, err := strconv.Atoi(alm.DaysBefore)
		if err != nil || days < 0 {
			return false, fmt.Errorf("alarm ID:%s invalid days_before %q: expected a non-negative integer", alm.ID, alm.DaysBefore)
		}
		eventDate = now.AddDate(0, 0, days)
	}
	weekNum := (eventDate.Day()-1)/7 + 1

	// year は後から追加した列なので、未設定(空)の既存行は "*" として扱う
	year := alm.Year
	if year == "" {
		year = "*"
	}

	labels := []string{"year", "month", "week_num", "day_of_week", "day_of_month", "hour"}
	figs := []string{year, alm.Month, alm.WeekNum, alm.DayOfWeek, alm.DayOfMonth, alm.Hour}
	comparison := []int{eventDate.Year(), int(eventDate.Month()), weekNum, int(eventDate.Weekday()), eventDate.Day(), now.Hour()}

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
