'use strict';
'require view';
'require form';
'require fs';
'require poll';
'require rpc';
'require uci';
'require ui';

// Wayfinder（寻路）的 LuCI 页面(服务 → Wayfinder（寻路）),由安装器装到
// /www/luci-static/resources/view/wayfinder/main.js。显示服务状态、已装版本与端口,
// 提供开机自启开关、启动 / 停止 / 重启、在新标签页打开面板,以及修改端口。
// 升级只接受离线安装包,本页没有检查更新或在线升级的入口。

var INIT = '/etc/init.d/wayfinder';

var callRcList = rpc.declare({
	object: 'rc',
	method: 'list',
	params: [ 'name' ],
	expect: { '': {} }
});

function loadStatus() {
	return L.resolveDefault(callRcList('wayfinder'), {}).then(function(res) {
		return (res && res.wayfinder) ? res.wayfinder : {};
	});
}

function loadManifest() {
	return L.resolveDefault(fs.read('/opt/wayfinder/manifest.json'), '').then(function(text) {
		try {
			return text ? JSON.parse(text) : null;
		}
		catch (e) {
			return null;
		}
	});
}

function row(label, value) {
	return E('tr', { 'class': 'tr' }, [
		E('td', { 'class': 'td left', 'width': '33%' }, [ label ]),
		E('td', { 'class': 'td left' }, [ value ])
	]);
}

return view.extend({
	load: function() {
		return Promise.all([ loadStatus(), loadManifest(), uci.load('wayfinder') ]);
	},

	setStatus: function(st) {
		this.bootEnabled = !!st.enabled;
		this.stateEl.textContent = st.running ? _('运行中') : _('未运行');
		this.bootBtn.textContent = this.bootEnabled ? _('已开启') : _('已关闭');
		this.bootBtn.className = 'btn cbi-button cbi-button-%s'.format(this.bootEnabled ? 'positive' : 'negative');
	},

	refresh: function() {
		return loadStatus().then(L.bind(this.setStatus, this));
	},

	runAction: function(action) {
		return fs.exec(INIT, [ action ]).then(function(res) {
			if (res.code != 0)
				throw new Error((res.stderr || res.stdout || '').trim() || 'exit %d'.format(res.code));
		}).catch(function(e) {
			ui.addNotification(null, E('p', [ _('执行 %s %s 失败：%s').format(INIT, action, e.message || e) ]));
		}).then(L.bind(this.refresh, this));
	},

	handleBoot: function(ev) {
		return this.runAction(this.bootEnabled ? 'disable' : 'enable');
	},

	render: function(data) {
		var mf = data[1];
		var port = uci.get('wayfinder', 'main', 'port') || '2026';
		var ro = !L.hasViewPermission() || null;
		var version = _('未找到 /opt/wayfinder/manifest.json');
		var m, s, o;

		if (mf && mf.version)
			version = _('%s（内核 %s）').format(mf.version, (mf.kernel && mf.kernel.version) || '-');

		var button = L.bind(function(label, action, style) {
			return E('button', {
				'class': 'btn cbi-button cbi-button-%s'.format(style),
				'click': ui.createHandlerFn(this, 'runAction', action),
				'disabled': ro
			}, [ label ]);
		}, this);

		this.stateEl = E('span', [ '-' ]);
		this.bootBtn = E('button', {
			'class': 'btn cbi-button',
			'click': ui.createHandlerFn(this, 'handleBoot'),
			'disabled': ro
		}, [ '-' ]);
		this.setStatus(data[0]);

		var info = E('div', { 'class': 'cbi-section' }, [
			E('h3', [ _('服务') ]),
			E('table', { 'class': 'table' }, [
				row(_('状态'), this.stateEl),
				row(_('已装版本'), version),
				row(_('面板端口'), port),
				row(_('开机自启'), this.bootBtn)
			]),
			E('div', { 'style': 'display:flex;flex-wrap:wrap;gap:.5em;margin-top:1em' }, [
				button(_('启动'), 'start', 'action'),
				button(_('停止'), 'stop', 'negative'),
				button(_('重启'), 'restart', 'action'),
				E('a', {
					'class': 'btn cbi-button cbi-button-apply',
					'href': 'http://%s:%s/'.format(window.location.hostname, port),
					'target': '_blank',
					'rel': 'noopener noreferrer'
				}, [ _('打开面板') ])
			])
		]);

		m = new form.Map('wayfinder');
		s = m.section(form.NamedSection, 'main', 'wayfinder', _('设置'));
		s.addremove = false;

		o = s.option(form.Value, 'port', _('面板端口'), _('1–65535。保存并应用后，服务按新端口重启。'));
		o.datatype = 'and(uinteger,range(1,65535))';
		o.rmempty = false;
		o.placeholder = '2026';

		poll.add(L.bind(this.refresh, this), 5);

		return m.render().then(function(mapEl) {
			return E('div', {}, [
				E('h2', [ 'Wayfinder（寻路）' ]),
				E('div', { 'class': 'cbi-map-descr' }, [
					_('基于 sing-box 的旁路由代理管理面板。升级只接受离线安装包：在电脑上下载安装包、校验文件与 install.sh 三个文件，核对 SHA-256 后放到路由器同一目录，运行 sh /opt/wayfinder/install.sh upgrade --package <安装包>。')
				]),
				info,
				mapEl
			]);
		});
	}
});
