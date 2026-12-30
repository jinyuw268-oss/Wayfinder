<script setup lang="ts">
defineProps<{ remaining: number }>()
</script>

<template>
  <div class="handoff-help">
    <p>本轮剩余 {{ remaining }} 秒。文件不延长有效期。</p>
    <details>
      <summary>交接文件说明</summary>
      <p>
        在同一台 Windows
        选择交接文件。默认只做被动读取。主动采集前，请在终端核准固定目标。还须核准受信接收器。以下四个参数须同时使用。
      </p>
      <ul>
        <li><code>-RoundFile</code></li>
        <li><code>-UseLocalBaseline</code></li>
        <li><code>-ControlledRound</code></li>
        <li><code>-UseLiveIntake</code></li>
      </ul>
      <p>接收器只用于核对本轮。脚本不会上传文件。</p>
      <p>文件不是授权。下载不会测量或上传结果。</p>
      <p>本机离线 JSON 只供查看。不会填入受保护结果。</p>
      <p>请用已批准的受信渠道提交终端文件。下载后每 6 秒只读补查本轮。关联成功或到期后停止。不要用离线报告代替交接。</p>
    </details>
  </div>
</template>

<style scoped>
.handoff-help summary {
  cursor: pointer;
}
.handoff-help p {
  margin: 0;
}

@media (max-width: 639px) {
  .handoff-help summary {
    min-height: var(--wf-touch-min, 44px);
    padding-block: var(--wf-space-3, 12px);
  }
}
</style>
