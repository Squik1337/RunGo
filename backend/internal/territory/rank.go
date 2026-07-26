package territory

import "math"

// RankNames — 13 рангов от «железа» до «бессмертного».
var RankNames = [...]string{
	"iron", "bronze", "silver", "gold", "platinum", "diamond", "master",
	"grandmaster", "legend", "mythic", "champion", "elite", "immortal",
}

// PointsPerRank — стоимость одного ранга в очках.
const PointsPerRank = 1000

// Stats — входные данные расчёта рейтинга.
type Stats struct {
	TotalAreaM2  float64
	DuelWins     int
	RunsLast7Day int
}

// Rank — ранг игрока и прогресс до следующего.
type Rank struct {
	Level       int
	Name        string
	ProgressPct float64
}

// Score вычисляет рейтинг: Area*0.5 + Wins*10 + ActivityBonus,
// где ActivityBonus = min(пробежки за 7 дней, 7) * 5.
func Score(s Stats) float64 {
	activity := s.RunsLast7Day
	if activity > 7 {
		activity = 7
	}
	if activity < 0 {
		activity = 0
	}
	return s.TotalAreaM2*0.5 + float64(s.DuelWins)*10 + float64(activity)*5
}

// RankFor возвращает ранг по накопленным очкам.
func RankFor(score float64) Rank {
	if score < 0 {
		score = 0
	}
	level := int(math.Floor(score / PointsPerRank))
	maxLevel := len(RankNames) - 1
	if level > maxLevel {
		level = maxLevel
	}
	progress := math.Mod(score, PointsPerRank) / PointsPerRank * 100
	if level == maxLevel {
		progress = 100
	}
	return Rank{Level: level, Name: RankNames[level], ProgressPct: progress}
}
