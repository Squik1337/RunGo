package duel

import (
	"errors"
	"testing"
	"time"
)

var now = time.Date(2026, 7, 26, 9, 0, 0, 0, time.UTC)

func pending(t *testing.T) Duel {
	t.Helper()
	d, err := New("challenger", "opponent", Distance5K, now)
	if err != nil {
		t.Fatalf("создание дуэли: %v", err)
	}
	d.ID = "duel-1"
	return d
}

func TestNewValidation(t *testing.T) {
	if _, err := New("a", "a", Distance1K, now); !errors.Is(err, ErrSelfDuel) {
		t.Fatalf("дуэль с собой: err = %v", err)
	}
	if _, err := New("a", "b", 3000, now); !errors.Is(err, ErrDistance) {
		t.Fatalf("нестандартная дистанция: err = %v", err)
	}
	d, err := New("a", "b", Distance1K, now)
	if err != nil {
		t.Fatalf("создание: %v", err)
	}
	if d.Status != StatusPending || d.DistanceM != Distance1K || !d.CreatedAt.Equal(now) {
		t.Fatalf("дуэль = %+v", d)
	}
	if !d.IsParticipant("a") || !d.IsParticipant("b") || d.IsParticipant("c") {
		t.Fatal("участники определяются неверно")
	}
}

func TestDeadlineAndExpiry(t *testing.T) {
	d := pending(t)
	if !d.Deadline().Equal(now.Add(AcceptTTL)) {
		t.Fatalf("срок ответа = %v", d.Deadline())
	}
	if d.Expired(now.Add(AcceptTTL - time.Minute)) {
		t.Fatal("вызов не должен истекать раньше срока")
	}
	if !d.Expired(now.Add(AcceptTTL + time.Minute)) {
		t.Fatal("вызов должен истекать после AcceptTTL")
	}

	accepted, err := Accept(d, "opponent", now)
	if err != nil {
		t.Fatalf("принятие: %v", err)
	}
	if !accepted.Deadline().Equal(now.Add(CompleteTTL)) {
		t.Fatalf("срок пробежки = %v", accepted.Deadline())
	}
	if accepted.Expired(now.Add(AcceptTTL + time.Minute)) {
		t.Fatal("принятая дуэль живёт до CompleteTTL")
	}

	expired := Expire(accepted, now.Add(CompleteTTL+time.Hour))
	if expired.Status != StatusExpired || expired.FinishedAt == nil {
		t.Fatalf("просроченная дуэль = %+v", expired)
	}
	if expired.Expired(now.Add(10 * CompleteTTL)) {
		t.Fatal("терминальный статус не истекает повторно")
	}
}

func TestAcceptAndDeclineRules(t *testing.T) {
	d := pending(t)

	if _, err := Accept(d, "challenger", now); !errors.Is(err, ErrNotParticipant) {
		t.Fatalf("вызывающий не может принять свой вызов: err = %v", err)
	}
	if _, err := Accept(d, "opponent", now.Add(AcceptTTL+time.Minute)); !errors.Is(err, ErrWrongStatus) {
		t.Fatalf("просроченный вызов: err = %v", err)
	}

	declined, err := Decline(d, "opponent", now)
	if err != nil {
		t.Fatalf("отклонение: %v", err)
	}
	if declined.Status != StatusDeclined || declined.FinishedAt == nil {
		t.Fatalf("отклонённая дуэль = %+v", declined)
	}
	if _, err := Decline(declined, "opponent", now); !errors.Is(err, ErrWrongStatus) {
		t.Fatalf("повторное отклонение: err = %v", err)
	}
	if _, err := Accept(declined, "opponent", now); !errors.Is(err, ErrWrongStatus) {
		t.Fatalf("принятие отклонённой: err = %v", err)
	}
	if _, err := Decline(d, "challenger", now); !errors.Is(err, ErrNotParticipant) {
		t.Fatalf("отклонение не соперником: err = %v", err)
	}
}

func result(runID string, distanceM, durationS float64) Result {
	return Result{RunID: runID, DistanceM: distanceM, DurationS: durationS, Finished: true}
}

func TestEligible(t *testing.T) {
	d := pending(t)
	if err := Eligible(d, result("r", 5000, 1500)); err != nil {
		t.Fatalf("подходящая пробежка: %v", err)
	}
	// Допуск ToleranceRatio закрывает погрешность GPS.
	if err := Eligible(d, result("r", 4960, 1500)); err != nil {
		t.Fatalf("недобег в пределах допуска: %v", err)
	}
	for _, bad := range []Result{
		result("r", 4000, 1500),
		{RunID: "r", DistanceM: 5000, DurationS: 1500},
		{RunID: "r", DistanceM: 5000, DurationS: 1500, Finished: true, IsSuspicious: true},
	} {
		if err := Eligible(d, bad); !errors.Is(err, ErrRunNotEligible) {
			t.Fatalf("%+v: err = %v", bad, err)
		}
	}
}

func TestSubmitDeterminesWinner(t *testing.T) {
	accepted, err := Accept(pending(t), "opponent", now)
	if err != nil {
		t.Fatalf("принятие: %v", err)
	}

	half, err := Submit(accepted, "challenger", result("run-c", 5000, 1500), Result{}, now)
	if err != nil {
		t.Fatalf("первый результат: %v", err)
	}
	if half.Status != StatusAccepted || half.RunChallengerID != "run-c" || half.WinnerID != "" {
		t.Fatalf("после одного результата = %+v", half)
	}
	if _, err := Submit(half, "challenger", result("run-c2", 5000, 1400), Result{}, now); !errors.Is(err, ErrAlreadySubmitted) {
		t.Fatalf("повторный результат: err = %v", err)
	}

	finished, err := Submit(half, "opponent", result("run-o", 5000, 1400), result("run-c", 5000, 1500), now)
	if err != nil {
		t.Fatalf("второй результат: %v", err)
	}
	if finished.Status != StatusFinished || finished.WinnerID != "opponent" || finished.FinishedAt == nil {
		t.Fatalf("итог дуэли = %+v", finished)
	}
	if _, err := Submit(finished, "challenger", result("run-x", 5000, 100), Result{}, now); !errors.Is(err, ErrWrongStatus) {
		t.Fatalf("результат в закрытую дуэль: err = %v", err)
	}
}

func TestSubmitChallengerWinsAndDraw(t *testing.T) {
	accepted, _ := Accept(pending(t), "opponent", now)

	withOpponent, err := Submit(accepted, "opponent", result("run-o", 5000, 1600), Result{}, now)
	if err != nil {
		t.Fatalf("результат соперника: %v", err)
	}
	faster, err := Submit(withOpponent, "challenger", result("run-c", 5000, 1500), result("run-o", 5000, 1600), now)
	if err != nil {
		t.Fatalf("результат вызывающего: %v", err)
	}
	if faster.WinnerID != "challenger" {
		t.Fatalf("победитель = %q, ожидался challenger", faster.WinnerID)
	}

	draw, err := Submit(withOpponent, "challenger", result("run-c", 5000, 1600), result("run-o", 5000, 1600), now)
	if err != nil {
		t.Fatalf("ничья: %v", err)
	}
	if draw.Status != StatusFinished || draw.WinnerID != "" {
		t.Fatalf("ничья = %+v", draw)
	}
}

func TestSubmitRejects(t *testing.T) {
	d := pending(t)
	if _, err := Submit(d, "challenger", result("r", 5000, 1500), Result{}, now); !errors.Is(err, ErrWrongStatus) {
		t.Fatalf("непринятая дуэль: err = %v", err)
	}

	accepted, _ := Accept(d, "opponent", now)
	if _, err := Submit(accepted, "stranger", result("r", 5000, 1500), Result{}, now); !errors.Is(err, ErrNotParticipant) {
		t.Fatalf("посторонний: err = %v", err)
	}
	if _, err := Submit(accepted, "challenger", result("r", 5000, 1500), Result{},
		now.Add(CompleteTTL+time.Hour)); !errors.Is(err, ErrWrongStatus) {
		t.Fatalf("просроченная дуэль: err = %v", err)
	}
	if _, err := Submit(accepted, "challenger", result("r", 1000, 300), Result{}, now); !errors.Is(err, ErrRunNotEligible) {
		t.Fatalf("короткая пробежка: err = %v", err)
	}
}
