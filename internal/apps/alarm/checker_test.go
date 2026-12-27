package alarm

import (
	"encoding/json"
	"io/ioutil"
	"strings"
	"testing"
	"time"

	"github.com/commojun/nyanbot/internal/masterdata/table"
	"github.com/commojun/nyanbot/internal/timeutil"
)

type AlarmTestCase struct {
	table.Alarm
	BaseMinuteDuration int    `json:"base_minute_duration,string"`
	Expected           bool   `json:"expected,string"`
	TimeStr            string `json:"time"`
	Time               time.Time
}

func ReadTestCase() ([]AlarmTestCase, error) {
	b, err := ioutil.ReadFile("testdata/alarm_test_case.json")
	if err != nil {
		return []AlarmTestCase{}, err
	}

	var cases []AlarmTestCase
	err = json.Unmarshal(b, &cases)
	if err != nil {
		return []AlarmTestCase{}, err
	}

	//stringからTime型へ
	for i, c := range cases {
		cases[i].Time, err = timeutil.JSTParse(c.TimeStr)
		if err != nil {
			return []AlarmTestCase{}, err
		}
	}

	return cases, nil
}

func TestCheck(t *testing.T) {
	cases, err := ReadTestCase()
	if err != nil {
		t.Fatal(err)
	}

	for _, c := range cases {
		alm := c.Alarm
		result, err := Check(&alm, c.Time, c.BaseMinuteDuration)
		if err != nil {
			t.Fatal(err)
		}
		if result != c.Expected {
			t.Fatalf("result is %t, but expected is %t for id %s", result, c.Expected, c.ID)
		}
	}
}

func TestCheck_InvalidDaysBefore(t *testing.T) {
	for _, value := range []string{"-1", "1.5", "*"} {
		alm := wildcardAlarm("42", "msg", "room")
		alm.DaysBefore = value
		match, err := Check(&alm, time.Time{}, 5)
		if match || err == nil || !strings.Contains(err.Error(), "ID:42 invalid days_before") {
			t.Errorf("days_before=%q: match=%t, err=%v", value, match, err)
		}
	}
}
