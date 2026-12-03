package model

import "math"

// CentsInPoint — сколько минимальных единиц содержится в одном балле.
// Хранение в центах делает списание и начисление точными для значений с двумя знаками.
const CentsInPoint = 100

// Cents переводит сумму в баллах в целые центы с округлением до ближайшего цента.
func Cents(points float64) int64 {
	return int64(math.Round(points * CentsInPoint))
}

// FromCents переводит центы обратно в баллы для JSON-ответа.
func FromCents(cents int64) float64 {
	return float64(cents) / CentsInPoint
}
