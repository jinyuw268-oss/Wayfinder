<!-- 卡片里的一个读数:标签(可带与曲线同色的色点)、数值与补充说明。 -->
<script setup lang="ts">
withDefaults(
  defineProps<{
    label: string
    value: string
    /** 曲线颜色的 token 名,如 --wf-accent。 */
    color?: string
    sub?: string
    /** 次要读数,字号小一档。 */
    minor?: boolean
    speed?: boolean
  }>(),
  { color: undefined, sub: undefined, minor: false, speed: false },
)
</script>

<template>
  <div class="figure">
    <span class="figure__label">
      <span v-if="color" class="figure__dot" :style="{ background: `var(${color})` }" aria-hidden="true" />
      {{ label }}
    </span>
    <span class="figure__value wf-num" :class="{ 'figure__value--minor': minor, 'figure__value--speed': speed }">{{
      value
    }}</span>
    <span v-if="sub" class="figure__sub wf-num">{{ sub }}</span>
  </div>
</template>

<style scoped>
.figure {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-1);
  min-width: 0;
}

.figure__label {
  display: inline-flex;
  align-items: center;
  gap: var(--wf-space-2);
  font-size: var(--wf-text-sm);
  color: var(--wf-text-2);
}

.figure__dot {
  flex: none;
  width: var(--wf-space-2);
  height: var(--wf-space-2);
  border-radius: var(--wf-radius-pill);
}

.figure__value {
  font-size: var(--wf-text-2xl);
  font-weight: var(--wf-weight-bold);
  line-height: var(--wf-leading-tight);
}

.figure__value--speed {
  font-size: var(--wf-text-hero);
  overflow-wrap: anywhere;
}

.figure__value--minor {
  font-size: var(--wf-text-lg);
  font-weight: var(--wf-weight-medium);
}

.figure__sub {
  font-size: var(--wf-text-xs);
  color: var(--wf-text-3);
}
</style>
