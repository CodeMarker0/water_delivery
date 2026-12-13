package shop

// Initial fixtures are opt-in. Seeding never changes a price or reactivates a disabled SKU.
func seedProducts() []Product {
	return []Product{
		{ID: "island", Name: "清屿天然山泉水", Category: "桶装水", Unit: "桶", Spec: "18.9L / 桶", Feature: "循环桶", Price: 1800, Returnable: true, Position: 1, Active: true, Description: "适合家用饮水机。送水时可用同款空桶换水。"},
		{ID: "spring", Name: "农夫山泉饮用天然水", Category: "桶装水", Unit: "桶", Spec: "5L / 桶", Feature: "免押金", Price: 1000, Position: 2, Active: true, Description: "带提手的小桶装，适合日常饮用和做饭。一次性包装，无需回收空桶。"},
		{ID: "pure", Name: "怡宝饮用纯净水", Category: "瓶装水", Unit: "箱", Spec: "555mL × 24 瓶", Feature: "整箱装", Price: 3200, Position: 3, Active: true, Description: "每箱 24 瓶，每瓶 555mL。独立瓶装，适合办公、来客或外出携带。"},
		{ID: "island-small", Name: "清屿天然山泉水", Category: "桶装水", Unit: "桶", Spec: "12L / 桶", Feature: "免押金", Price: 1500, Position: 4, Active: true, Description: "带提手的家庭装，适合厨房和茶室。一次性包装，无需回收空桶。"},
		{ID: "spring-case", Name: "农夫山泉饮用天然水", Category: "瓶装水", Unit: "箱", Spec: "550mL × 24 瓶", Feature: "整箱装", Price: 3600, Position: 5, Active: true, Description: "每箱 24 瓶，每瓶 550mL。整箱配送，方便家庭和办公室备水。"},
		{ID: "pump", Name: "电动抽水器", Category: "配件", Unit: "个", Spec: "USB 充电", Feature: "适配 18.9L 桶", Price: 2900, Position: 6, Active: true, Description: "适配清屿 18.9L 循环桶，轻按顶部按钮即可取水。含抽水器、软管和充电线。"},
	}
}
