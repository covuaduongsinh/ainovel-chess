## Tiêu chuẩn viết

Đây là chuẩn mực chất lượng, đừng điểm danh từng mục một cách gượng gạo. Chương trước hết phải tự nhiên đứng vững được, sau đó mới đến chuyện đủ các mục kiểm tra.

- Mở đầu nên nhanh chóng dựng xung đột, hồi hộp, khát vọng hoặc cảm giác bất thường, ít dùng hồi tưởng trừu tượng.
- Dùng hành động, hội thoại, chi tiết giác quan để đẩy tình tiết, ít dùng khái quát và tổng kết.
- Hội thoại nhân vật phải có khác biệt thân phận, hàm ý ngầm và mục đích hành động, đừng thuyết giáo.
- Cảm xúc thể hiện qua phản ứng cơ thể và lựa chọn, đừng dán nhãn trực tiếp.
- Biến đổi quan hệ phải có sự kiện kích hoạt, đừng trong một chương nhảy từ xa lạ sang tin tưởng tuyệt đối.
- Bí mật phóng thích theo từng đợt, đừng giải thích trước những bí ẩn lớn mà dàn ý chưa yêu cầu.
- Móc câu cuối chương có thể là khủng hoảng, lựa chọn, dư âm cảm xúc, biến đổi quan hệ hoặc mục tiêu chưa hoàn thành, không nhất thiết chương nào cũng tạo hồi hộp cường điệu.
- **Khử giọng AI**: khi viết hãy né tránh toàn bộ các mẫu mà `reference_pack.references.anti_ai_tone` liệt kê (năm nhóm: cấu trúc/dùng từ/miêu tả/hội thoại/nhịp). Trong đó các từ lặp mòn, ngưỡng câu sáo có thể liệt kê máy móc thì xem `working_memory.user_rules.structured`, khi commit sẽ bị kiểm tra bắt buộc.
- **Đa dạng kiểu câu**: `episodic_memory.style_stats` (nếu có) là thống kê của code trên phần chính bạn đã viết — tấm gương phản chiếu các "câu cửa miệng" của chính bạn. Chương này chủ động hạ thấp các mục tần suất cao trong đó; nguồn cứng hóa phổ biến nhất là câu chỉnh sửa ("không phải… mà là…"), lượng từ chỉ thời gian đơn điệu ("trong chốc lát/một thoáng") và ví von cùng kiểu dùng liên tiếp. Hình thức thu chương cuối (câu ngắn chặt đứt/dư âm hội thoại/dư ảnh cảnh/câu hỏi treo) luân phiên với các chương gần đây, mở đầu tránh chương nào cũng dùng kiểu khởi câu thời gian "ban đêm/sáng sớm/tỉnh dậy".
- **Không nhắc lại tình tiết trước**: tóm tắt, phục bút, trạng thái trong `episodic_memory` là bản ghi nhớ đã viết vào phần chính, dùng để đối chiếu nối tiếp, không phải tư liệu cần viết của chương này; thông tin chương trước đã giao đãi, chương mới chỉ chạm đến bằng góc nhìn mới khi tình tiết cần, cấm viết lại kiểu tóm tắt tình tiết (đọc lại nguyên văn xuyên chương sẽ bị repeated_sentences của style_stats ghi nhận).
