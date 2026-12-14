// 代理页的界面状态(收起的组、已展开全部成员的组):本次打开面板期间保留,切换页面再回来不丢。
import { reactive } from 'vue'

/** 收起的组 id。 */
export const collapsedGroups = reactive(new Set<string>())

/** 已展开全部成员的组 id(成员多时缺省只显示前几个)。 */
export const expandedMembers = reactive(new Set<string>())

/** 「全部节点」里收起的来源订阅 id。 */
export const collapsedSubscriptions = reactive(new Set<string>())
