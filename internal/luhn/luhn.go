// Package luhn проверяет номер заказа алгоритмом Луна.
// Номер — непустая последовательность цифр произвольной длины.
package luhn

// Valid сообщает, состоит ли number только из цифр и сходится ли контрольная сумма Луна.
func Valid(number string) bool {
	if number == "" {
		return false
	}

	var sum int
	double := false
	for i := len(number) - 1; i >= 0; i-- {
		digit := number[i]
		if digit < '0' || digit > '9' {
			return false
		}
		n := int(digit - '0')
		if double {
			n *= 2
			if n > 9 {
				n -= 9
			}
		}
		sum += n
		double = !double
	}
	return sum%10 == 0
}
