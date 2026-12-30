<!-- 12 色选择。只改颜色，编号由服务端保留。 -->
<script setup lang="ts">
const model = defineModel<number>({ required: true })
const colors = ['靛蓝', '堇紫', '玫红', '天蓝', '橙色', '橄榄', '桃红', '青色', '深紫', '宝蓝', '品红', '翠绿']
</script>

<template>
  <div class="colors" role="radiogroup" aria-label="线路颜色">
    <label v-for="(name, c) in colors" :key="c" class="colors__item">
      <input v-model="model" class="colors__input" type="radio" :value="c" :aria-label="name" />
      <span class="colors__swatch" :style="{ background: `var(--wf-line-${c})` }" />
    </label>
  </div>
</template>

<style scoped>
.colors {
  display: flex;
  flex-wrap: wrap;
  gap: var(--wf-space-2);
}

.colors__item {
  position: relative;
  width: 28px;
  height: 28px;
}

.colors__input {
  position: absolute;
  inset: 0;
  margin: 0;
  opacity: 0;
}

.colors__swatch {
  display: block;
  width: 28px;
  height: 28px;
  border-radius: var(--wf-radius-sm);
  box-shadow: inset 0 0 0 1px var(--wf-border);
}

.colors__input:checked + .colors__swatch {
  box-shadow: inset 0 0 0 2px var(--wf-text);
}

.colors__input:focus-visible + .colors__swatch {
  outline: 2px solid var(--wf-accent);
}
@media (max-width: 639px) {
  .colors__item {
    display: grid;
    place-items: center;
    width: var(--wf-touch-min);
    height: var(--wf-touch-min);
  }
}
</style>
