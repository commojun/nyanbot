# nyanbot
linebotを作りたい

- スプレッドシート上でcrontab的な使用感のデータを設定し定期的にメッセージを送る
- 相手の発言に応じていろいろな返答をしてくれる

## Architecture

This bot loads data from a Google Sheet into memory on startup. Data is cached in memory for the lifetime of the pod.

## Go 版の `alarm` シート

`year`・`month`・`day_of_month`・`day_of_week`・`week_num` には予定日を、`hour`・`minute` には通知時刻を指定します。
`week_num` は 1〜7 日が第 1 週、8〜14 日が第 2 週です。指定しない日付の条件には `*` を入れます。
`days_before` には予定日の何日前に通知するかを 0 以上の整数で指定します。空欄・列なし・`0` は当日通知です。

| 通知内容 | day_of_week | week_num | days_before | hour | minute |
| --- | --- | --- | --- | --- | --- |
| 明日は第 2 水曜日 | 3 | 2 | 1 | 23 | 0 |
| 今日は第 2 水曜日 | 3 | 2 | 0 | 7 | 0 |

旧式の `week_num` を使った前日通知は、Go 版の再開前に移行してください。
`alarm` シートに `days_before` と `year` の列を追加し、第 2・第 4 水曜の前日通知は `week_num` を 2・4 のまま、`day_of_week` を 2（火）から 3（水）に変更し、`days_before` を 1 にします。
二重送信を避けるため、Go 版と GAS 版を同時に動かさないでください。

## Data Updates

To update the data from the Google Sheet, the corresponding Kubernetes pods must be restarted. The Makefile contains helper commands for this:

- `make restart/server`
- `make restart/alarm`
- `make restart/anniversary`
- `make restart/all`
