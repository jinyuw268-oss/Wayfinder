package punct

// 写给人看的中文里,仍要留半角的个别句子。每条写原因。
// 能归进检查规则的不要写进来。
var kept = []Allow{
	{File: "tools/repocheck/wording.go", Text: "字节数, SHA-256", Reason: "逗号是旧名清单里字节数和校验值之间的分隔符，要照着这个写法"},
	{File: "packaging/package/kernel.go", Text: "本文件经 Wayfinder 修改(", Reason: "这句修改声明要和内核构建脚本里的原文一致，脚本不在这次范围内"},
	{File: "packaging/package/kernel.go", Text: ";各补丁的说明见本模块根目录的", Reason: "分号同样要和内核构建脚本里的原文一致，脚本不在这次范围内"},
}
