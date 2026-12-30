<script setup lang="ts">
import { SettingsSection } from '@/views/shared'
</script>

<template>
  <div class="wf-stack">
    <SettingsSection title="远程管理" description="用安卓手机管理家中的寻路。">
      <div class="wf-card wf-stack">
        <p>主插件默认只提供本地功能。此页无法确认扩展是否已安装。</p>
        <SettingsSection level="h3" title="尚未安装">
          <p>请家中管理员核对主插件版本。另行安装同版管理扩展。</p>
          <p>请参阅《手机远程管理与恢复手册》。先保留本地管理通道。</p>
        </SettingsSection>
        <SettingsSection level="h3" title="已有管理扩展">
          <p>请在受信任的电脑上操作。按手册连接本机管理页。</p>
          <p>核对 HTTPS 证书后重新登录。证书异常时请停止操作。</p>
          <p>启用、配对和撤销都在该页完成。也可检查连接或准备恢复包。</p>
        </SettingsSection>
      </div>
    </SettingsSection>
    <SettingsSection title="保护管理入口">
      <div class="wf-card wf-stack">
        <p>不要将普通面板开放到公网。本机管理页也只供本地使用。</p>
        <p>不要在手机里输入面板密码。恢复密钥请离线保管。</p>
      </div>
    </SettingsSection>
  </div>
</template>
