package postgres

import "testing"

func TestTotalPages(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		total int64
		size  int
		want  int
	}{
		{total: 0, size: 20, want: 1},
		{total: 1, size: 20, want: 1},
		{total: 20, size: 20, want: 1},
		{total: 21, size: 20, want: 2},
		{total: 153, size: 20, want: 8},
	} {
		if got := totalPages(test.total, test.size); got != test.want {
			t.Fatalf("totalPages(%d, %d)=%d, want %d", test.total, test.size, got, test.want)
		}
	}
}
