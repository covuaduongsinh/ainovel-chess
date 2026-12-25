package domain

import (
	"reflect"
	"testing"
)

func TestRestoreOwnPlants(t *testing.T) {
	cases := []struct {
		name string
		prev []ForeshadowUpdate
		next []ForeshadowUpdate
		want []ForeshadowUpdate
	}{
		{
			name: "viết lại biến plant của chương thành advance: bổ sung plant vào đầu hàng",
			prev: []ForeshadowUpdate{{ID: "f_photo", Action: "plant", Description: "ảnh cũ ở đập tràn"}},
			next: []ForeshadowUpdate{{ID: "f_photo", Action: "advance"}},
			want: []ForeshadowUpdate{
				{ID: "f_photo", Action: "plant", Description: "ảnh cũ ở đập tràn"},
				{ID: "f_photo", Action: "advance"},
			},
		},
		{
			name: "viết lại làm mất hẳn plant của chương: vẫn bổ sung lại",
			prev: []ForeshadowUpdate{{ID: "f_photo", Action: "plant", Description: "ảnh cũ ở đập tràn"}},
			next: nil,
			want: []ForeshadowUpdate{{ID: "f_photo", Action: "plant", Description: "ảnh cũ ở đập tràn"}},
		},
		{
			name: "bản ghi mới đã tự khai báo plant: không bổ sung trùng",
			prev: []ForeshadowUpdate{{ID: "f_photo", Action: "plant", Description: "mô tả cũ"}},
			next: []ForeshadowUpdate{{ID: "f_photo", Action: "plant", Description: "mô tả mới"}},
			want: []ForeshadowUpdate{{ID: "f_photo", Action: "plant", Description: "mô tả mới"}},
		},
		{
			name: "bản ghi cũ chỉ có advance/resolve: không có plant để bổ sung",
			prev: []ForeshadowUpdate{{ID: "f_photo", Action: "advance"}, {ID: "f_key", Action: "resolve"}},
			next: []ForeshadowUpdate{{ID: "f_photo", Action: "resolve"}},
			want: []ForeshadowUpdate{{ID: "f_photo", Action: "resolve"}},
		},
		{
			name: "nhiều plant được bổ sung theo thứ tự gốc và đều đứng trước advance",
			prev: []ForeshadowUpdate{
				{ID: "f_a", Action: "plant", Description: "Giáp"},
				{ID: "f_b", Action: "plant", Description: "Ất"},
			},
			next: []ForeshadowUpdate{{ID: "f_a", Action: "advance"}},
			want: []ForeshadowUpdate{
				{ID: "f_a", Action: "plant", Description: "Giáp"},
				{ID: "f_b", Action: "plant", Description: "Ất"},
				{ID: "f_a", Action: "advance"},
			},
		},
		{
			name: "nộp lần đầu không có bản ghi cũ: trả về nguyên trạng",
			prev: nil,
			next: []ForeshadowUpdate{{ID: "f_photo", Action: "plant", Description: "ảnh cũ ở đập tràn"}},
			want: []ForeshadowUpdate{{ID: "f_photo", Action: "plant", Description: "ảnh cũ ở đập tràn"}},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := RestoreOwnPlants(tc.prev, tc.next)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("RestoreOwnPlants() = %+v, want %+v", got, tc.want)
			}
		})
	}
}
