package subscription

// 子包经本包引入,随 cmd/wayfinder 功能包清单里的本包一起登记,清单不另加条目。
import _ "wayfinder/internal/subscription/sharelink" // 订阅分享
