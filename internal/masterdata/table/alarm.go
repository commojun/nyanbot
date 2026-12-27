package table

type Alarm struct {
	ID         string `json:"id"`
	Year       string `json:"year" table:"optional"` // 空なら "*" 扱い
	Minute     string `json:"minute"`
	Hour       string `json:"hour"`
	DayOfMonth string `json:"day_of_month"`
	Month      string `json:"month"`
	DayOfWeek  string `json:"day_of_week"`
	WeekNum    string `json:"week_num"`
	DaysBefore string `json:"days_before" table:"optional"` // 予定日の何日前に通知するか。空なら当日
	Message    string `json:"message"`
	RoomKey    string `json:"room_key"`
}
