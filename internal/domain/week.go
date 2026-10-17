package domain

import "time"

// IsoWeek: número da semana ISO 8601 (2026-W38 -> 38). A semana começa
// na segunda e a semana 1 contém a primeira quinta-feira do ano —
// mesma regra de GetIsoWeekNumber (C#) e getIsoWeek (JS).
func IsoWeek(t *time.Time) *int {
	if t == nil {
		return nil
	}
	_, w := t.ISOWeek()
	return &w
}

func storedWeek(w *int) *int {
	if w != nil && *w >= 1 && *w <= 53 {
		return w
	}
	return nil
}

// RecordWeek: Semana Embarque gravada, ou a semana da Previsão de Início
// para linhas que nunca passaram por importação.
func RecordWeek(t *Trip) *int {
	if s := storedWeek(t.SemanaEmbarque); s != nil {
		return s
	}
	return IsoWeek(t.PrevisaoInicio)
}

// RecordDeliveryWeek: Semana Entrega gravada, ou a da Previsão de Entrega.
func RecordDeliveryWeek(t *Trip) *int {
	if s := storedWeek(t.SemanaEntrega); s != nil {
		return s
	}
	return IsoWeek(t.PrevisaoEntrega)
}

// ApplySemanaByAe replica ApplySemanaByAe do C#: a semana de cada linha sai
// da MENOR data entre os documentos da mesma AE na competência; linha sem
// AE usa a própria data; linha sem data nenhuma fica como está. Devolve
// as linhas alteradas.
func ApplySemanaByAe(trips []*Trip, dateKey, weekKey string) []*Trip {
	menor := map[string]time.Time{}
	for _, t := range trips {
		d := t.Get(dateKey).T
		ae := AeKey(t.AutEmbarque)
		if d == nil || ae == "" {
			continue
		}
		if m, ok := menor[ae]; !ok || d.Before(m) {
			menor[ae] = *d
		}
	}

	var changed []*Trip
	for _, t := range trips {
		ae := AeKey(t.AutEmbarque)
		var base *time.Time
		if m, ok := menor[ae]; ae != "" && ok {
			base = &m
		} else if d := t.Get(dateKey).T; d != nil {
			base = d
		} else {
			continue
		}
		w := IsoWeek(base)
		cur := t.Get(weekKey).I
		if cur != nil && *cur == *w {
			continue
		}
		_ = t.Set(weekKey, Value{Kind: KInt, I: w})
		changed = append(changed, t)
	}
	return changed
}

// RefreshWeeks aplica as duas semanas (embarque e entrega) e devolve as
// linhas tocadas, sem repetição.
func RefreshWeeks(trips []*Trip) []*Trip {
	seen := map[*Trip]bool{}
	var out []*Trip
	for _, t := range ApplySemanaByAe(trips, "previsaoInicio", "semanaEmbarque") {
		if !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	for _, t := range ApplySemanaByAe(trips, "previsaoEntrega", "semanaEntrega") {
		if !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	return out
}
