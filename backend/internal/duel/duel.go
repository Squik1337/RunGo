// Package duel описывает правила дуэлей: кто с кем бежит, какая дистанция
// зачитывается и кто побеждает.
package duel

import (
	"errors"
	"time"
)

// Status — состояние дуэли.
type Status string

const (
	StatusPending  Status = "pending"
	StatusAccepted Status = "accepted"
	StatusFinished Status = "finished"
	StatusDeclined Status = "declined"
	StatusExpired  Status = "expired"
)

// Допустимые дистанции дуэли в метрах.
const (
	Distance1K = 1000
	Distance5K = 5000
)

// Сроки: столько есть на принятие вызова и столько — на саму пробежку.
const (
	AcceptTTL   = 24 * time.Hour
	CompleteTTL = 48 * time.Hour
)

// ToleranceRatio задаёт допуск на недобег: GPS-дистанция редко совпадает с
// целевой ровно, поэтому зачитывается 99% дистанции.
const ToleranceRatio = 0.99

// Ошибки правил дуэли.
var (
	ErrSelfDuel         = errors.New("нельзя вызвать на дуэль самого себя")
	ErrDistance         = errors.New("допустимые дистанции дуэли — 1000 и 5000 метров")
	ErrNotParticipant   = errors.New("пользователь не участвует в дуэли")
	ErrWrongStatus      = errors.New("действие недопустимо в текущем статусе дуэли")
	ErrAlreadySubmitted = errors.New("пробежка для дуэли уже засчитана")
	ErrRunNotEligible   = errors.New("пробежка не подходит для дуэли")
)

// Duel — вызов между двумя бегунами.
type Duel struct {
	ID              string
	ChallengerID    string
	OpponentID      string
	DistanceM       int
	Status          Status
	WinnerID        string
	RunChallengerID string
	RunOpponentID   string
	CreatedAt       time.Time
	FinishedAt      *time.Time
}

// Result — итог пробежки участника, по которому определяется победитель.
type Result struct {
	RunID        string
	DistanceM    float64
	DurationS    float64
	IsSuspicious bool
	Finished     bool
}

// New проверяет параметры вызова и создаёт дуэль в статусе pending.
func New(challengerID, opponentID string, distanceM int, now time.Time) (Duel, error) {
	if challengerID == opponentID {
		return Duel{}, ErrSelfDuel
	}
	if distanceM != Distance1K && distanceM != Distance5K {
		return Duel{}, ErrDistance
	}
	return Duel{
		ChallengerID: challengerID,
		OpponentID:   opponentID,
		DistanceM:    distanceM,
		Status:       StatusPending,
		CreatedAt:    now,
	}, nil
}

// IsParticipant сообщает, участвует ли пользователь в дуэли.
func (d Duel) IsParticipant(userID string) bool {
	return userID == d.ChallengerID || userID == d.OpponentID
}

// Deadline возвращает момент, после которого дуэль считается просроченной:
// вызов ждёт ответа AcceptTTL, принятая дуэль — CompleteTTL.
func (d Duel) Deadline() time.Time {
	if d.Status == StatusPending {
		return d.CreatedAt.Add(AcceptTTL)
	}
	return d.CreatedAt.Add(CompleteTTL)
}

// Expired сообщает, истёк ли срок незакрытой дуэли.
func (d Duel) Expired(now time.Time) bool {
	if d.Status != StatusPending && d.Status != StatusAccepted {
		return false
	}
	return now.After(d.Deadline())
}

// Accept принимает вызов; принять его может только соперник.
func Accept(d Duel, userID string, now time.Time) (Duel, error) {
	if userID != d.OpponentID {
		return d, ErrNotParticipant
	}
	if d.Status != StatusPending {
		return d, ErrWrongStatus
	}
	if d.Expired(now) {
		return d, ErrWrongStatus
	}
	d.Status = StatusAccepted
	return d, nil
}

// Decline отклоняет вызов.
func Decline(d Duel, userID string, now time.Time) (Duel, error) {
	if userID != d.OpponentID {
		return d, ErrNotParticipant
	}
	if d.Status != StatusPending {
		return d, ErrWrongStatus
	}
	d.Status = StatusDeclined
	finishedAt := now
	d.FinishedAt = &finishedAt
	return d, nil
}

// Expire переводит просроченную дуэль в терминальный статус.
func Expire(d Duel, now time.Time) Duel {
	d.Status = StatusExpired
	finishedAt := now
	d.FinishedAt = &finishedAt
	return d
}

// Eligible проверяет, годится ли пробежка как результат дуэли.
func Eligible(d Duel, result Result) error {
	if !result.Finished || result.IsSuspicious {
		return ErrRunNotEligible
	}
	if result.DistanceM < float64(d.DistanceM)*ToleranceRatio {
		return ErrRunNotEligible
	}
	return nil
}

// Submit засчитывает пробежку участника. Когда оба результата на месте, дуэль
// закрывается: побеждает меньшее время, при равенстве фиксируется ничья.
func Submit(d Duel, userID string, result Result, opponentResult Result, now time.Time) (Duel, error) {
	if !d.IsParticipant(userID) {
		return d, ErrNotParticipant
	}
	if d.Status != StatusAccepted {
		return d, ErrWrongStatus
	}
	if d.Expired(now) {
		return d, ErrWrongStatus
	}
	if err := Eligible(d, result); err != nil {
		return d, err
	}

	if userID == d.ChallengerID {
		if d.RunChallengerID != "" {
			return d, ErrAlreadySubmitted
		}
		d.RunChallengerID = result.RunID
	} else {
		if d.RunOpponentID != "" {
			return d, ErrAlreadySubmitted
		}
		d.RunOpponentID = result.RunID
	}

	if d.RunChallengerID == "" || d.RunOpponentID == "" {
		return d, nil
	}

	challengerRes, opponentRes := result, opponentResult
	if userID == d.OpponentID {
		challengerRes, opponentRes = opponentResult, result
	}
	d.Status = StatusFinished
	finishedAt := now
	d.FinishedAt = &finishedAt
	switch {
	case challengerRes.DurationS < opponentRes.DurationS:
		d.WinnerID = d.ChallengerID
	case opponentRes.DurationS < challengerRes.DurationS:
		d.WinnerID = d.OpponentID
	}
	return d, nil
}
