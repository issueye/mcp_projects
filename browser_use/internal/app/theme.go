package app

// browser-use 的界面体系是 Lobe UI：控件来自 github.com/lobehub/lobe-mygo，
// 颜色、圆角、字号与阴影都取自 Lobe 的 Token（pkg/theme）。
//
// 视图在每帧开头调用 theme.Apply(c)，由它按系统外观选亮/暗 Token；其余部件
// 只通过 theme.TokensOf(c) 取语义色，不再自带一套调色板。参考文档：
// https://mygo.lobehub.com/ 。应用品牌只保留两件事：标题栏里的应用图标与名称，
// 以及「代理在场」用 Lobe 的 Primary / Info / Warning 状态色表达。
