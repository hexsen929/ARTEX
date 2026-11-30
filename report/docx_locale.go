package report

// Saved evidence and report bodies retain their original language. These labels
// only control the generated cover, contents and attachment headings.
func docxLabel(locale, key string) string {
	labels := map[string]map[string]string{
		"zh-CN": {
			"Saved security audit report": "已保存安全审计报告", "Prepared by": "编制单位", "Client": "委托单位", "Personnel": "项目人员", "Generated": "生成时间", "Contents": "目录", "Update this table of contents in Word": "请在 Word 中更新目录", "Saved images — record #%d": "已保存图片 — 记录 #%d",
			"This document exports saved records. Exporting it performs no new tests and does not change their verification or evidence status. Saved text is not translated.": "本报告导出已保存记录，不执行新测试，也不改变验证或证据状态；已保存正文保留原始语言。",
		},
		"tr": {
			"Saved security audit report": "Kayıtlı güvenlik denetimi raporu", "Prepared by": "Hazırlayan", "Client": "Müşteri", "Personnel": "Personel", "Generated": "Oluşturulma zamanı", "Contents": "İçindekiler", "Update this table of contents in Word": "Bu içindekiler tablosunu Word'de güncelleyin", "Saved images — record #%d": "Kayıtlı görseller — kayıt #%d",
			"This document exports saved records. Exporting it performs no new tests and does not change their verification or evidence status. Saved text is not translated.": "Bu belge kayıtlı bulguları dışa aktarır; yeni test yapmaz, doğrulama veya kanıt durumlarını değiştirmez. Kayıtlı metin çevrilmez.",
		},
		"vi": {
			"Saved security audit report": "Báo cáo kiểm tra bảo mật đã lưu", "Prepared by": "Đơn vị thực hiện", "Client": "Khách hàng", "Personnel": "Nhân sự", "Generated": "Thời gian tạo", "Contents": "Mục lục", "Update this table of contents in Word": "Cập nhật mục lục này trong Word", "Saved images — record #%d": "Ảnh đã lưu — bản ghi #%d",
			"This document exports saved records. Exporting it performs no new tests and does not change their verification or evidence status. Saved text is not translated.": "Tài liệu xuất các bản ghi đã lưu; không chạy thử nghiệm mới hoặc thay đổi trạng thái xác minh và bằng chứng. Nội dung đã lưu giữ nguyên ngôn ngữ.",
		},
	}
	if value := labels[locale][key]; value != "" {
		return value
	}
	return key
}
