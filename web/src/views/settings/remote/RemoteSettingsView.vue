<script setup lang="ts">
import { AdminPhoneBinding, SettingsSection } from '@/views/shared'
</script>

<template>
  <div class="wf-stack remote">
    <SettingsSection title="远程管理" description="用安卓手机管理家中的寻路。">
      <template #actions>
        <AdminPhoneBinding primary />
      </template>
      <dl class="wf-card steps">
        <dt>在家绑定</dt>
        <dd>手机连上家中网络。在寻路 App 扫码、验证并确认。</dd>
        <dt>外出管理</dt>
        <dd>在手机上授权并选择域名。旁路由自动配置 Cloudflare。不要将本面板开放到公网。</dd>
        <dt>日常手机</dt>
        <dd>管理手机也能走代理。绑定不会更改「终端分流」设置。</dd>
      </dl>
    </SettingsSection>
    <details class="wf-card">
      <summary>旧版管理扩展与恢复</summary>
      <div class="wf-stack legacy">
        <p>此页无法确认扩展是否已安装。请参阅《手机远程管理与恢复手册》。</p>
        <SettingsSection level="h3" title="尚未安装">
          <p>旧版需另行安装同版管理扩展。先保留本地管理通道。</p>
        </SettingsSection>
        <SettingsSection level="h3" title="已有管理扩展">
          <p>请在受信任的电脑上操作。按手册连接本机管理页。</p>
          <p>核对 HTTPS 证书后重新登录。证书异常时请停止操作。</p>
          <p>可在该页配对、撤销或准备恢复包。本机管理页只供本地使用。</p>
          <p>不要在手机里输入面板密码。恢复密钥请离线保管。</p>
        </SettingsSection>
      </div>
    </details>
  </div>
</template>

<style scoped>
.remote {
  max-width: 48rem;
}

.steps {
  display: grid;
  grid-template-columns: max-content minmax(0, 1fr);
  gap: var(--wf-space-4);
  margin: 0;
}

dt {
  font-weight: var(--wf-weight-bold);
}

dd {
  margin: 0;
}

@media (max-width: 639px) {
  .steps {
    grid-template-columns: minmax(0, 1fr);
    gap: var(--wf-space-1);
  }

  dt:not(:first-child) {
    margin-top: var(--wf-space-2);
  }
}

summary {
  cursor: pointer;
  font-weight: var(--wf-weight-bold);
}

.legacy {
  padding-top: var(--wf-space-4);
}
</style>
