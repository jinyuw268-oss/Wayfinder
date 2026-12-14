// kernel/ 下是内核构建的输入(对上游源码的补丁与新增文件),由 kernel/build.sh 放进上游源码树后才能编译。
// 这个 go.mod 只为把它们与面板模块的 ./... 隔开(嵌套模块不属于面板模块),本身不用于构建。
module wayfinder/kernel

go 1.25.5
