<!--
  面板设置「备份与恢复」:导出备份(订阅连同订阅分享、链式代理、终端分流、共享网络可选),下载为带日期的 JSON 文件;
  恢复:选文件 → 检查基本结构 → 选替换或追加 → 确认(按备份里实际带了的部分说明会覆盖或追加什么)
  → 显示各部分导入 / 跳过条数与下发结果。
-->
<script setup lang="ts">
import { computed, reactive, ref, shallowRef, useId } from 'vue'
import { Download, FileUp, LoaderCircle, Upload } from '@lucide/vue'
import {
  api,
  importModeValues,
  type BackupFile,
  type BackupImportRequest,
  type BackupImportResult,
  type BackupScope,
  type ImportMode,
} from '@/api'
import { showToast } from '@/composables/useToast'
import { formatBytes } from '@/styles/semantic'
import {
  ChoiceCards,
  describeApply,
  describeError,
  downloadJson,
  formatDateTime,
  SettingsSection,
  stampedFileName,
  useAction,
  useConfirm,
} from '@/views/shared'
import {
  alwaysIncludedParts,
  backupParts,
  checkBackupFile,
  importRows,
  optionalParts,
  restoreEffect,
} from '../backupFile'

const emit = defineEmits<{ restored: [result: BackupImportResult] }>()
const confirm = useConfirm()

// ---------- 导出 ----------
// 可选部分默认都勾上;订阅连同订阅分享(见 BackupScope 的说明)。
const scope = reactive<BackupScope>({ subscriptions: true, chains: true, terminals: true, sharedServers: true })
const exporter = useAction((include: BackupScope) => api.backupExport({ include }), {
  success: false,
  failure: '导出备份失败',
})
const exporting = computed(() => exporter.busy.value)

async function onExport() {
  const r = await exporter.run({ ...scope })
  if (!r.ok) return
  const name = stampedFileName('wayfinder-backup', r.value.createdAt)
  downloadJson(name, r.value)
  showToast(`已导出备份：${name}`, 'ok')
}

// ---------- 恢复 ----------
interface Picked {
  name: string
  size: number
  file: BackupFile
}
interface Restored {
  mode: ImportMode
  fileName: string
  value: BackupImportResult
}

const modeInfo: Record<ImportMode, { label: string; description: string }> = {
  replace: {
    label: '替换',
    description: '这些部分会整体覆盖。原有内容不再保留。',
  },
  append: {
    label: '追加',
    description: '列表追加到现有内容后。重名的跳过。其余设置保持现状。',
  },
}
const modeOptions = importModeValues.map((m) => ({
  value: m,
  title: modeInfo[m].label,
  desc: modeInfo[m].description,
}))

const fileEl = ref<HTMLInputElement>()
const picked = shallowRef<Picked>()
const pickError = ref('')
const reading = ref(false)
const mode = ref<ImportMode>('replace')
const restored = shallowRef<Restored>()
const pickStatusId = useId()
const exportTitleId = useId()
const restoreTitleId = useId()
const resultTitleId = useId()

const importer = useAction((body: BackupImportRequest) => api.backupImport(body), {
  success: '已恢复备份',
  failure: '恢复备份失败',
})
const importing = computed(() => importer.busy.value)

async function onPick(ev: Event) {
  const input = ev.target as HTMLInputElement
  const f = input.files?.[0]
  // 清空选择,同一个文件改过后可以再选一次。
  input.value = ''
  if (!f) return
  picked.value = undefined
  pickError.value = ''
  restored.value = undefined
  reading.value = true
  try {
    const check = checkBackupFile(await f.text())
    if (check.ok) picked.value = { name: f.name, size: f.size, file: check.file }
    else pickError.value = `「${f.name}」不能用来恢复：${check.reason}。`
  } catch (err) {
    pickError.value = `读不了「${f.name}」：${err instanceof Error ? err.message : String(err)}`
  } finally {
    reading.value = false
  }
}

// 按备份文件 settings 里实际带了的部分列出(不按 include 推断),预览与确认框都用它。
const pickedParts = computed(() => (picked.value ? backupParts(picked.value.file) : undefined))
const pickedList = computed(() => pickedParts.value?.all.join('、') || '没有可恢复的部分')

async function onRestore() {
  const p = picked.value
  const parts = pickedParts.value
  if (!p || !parts || importing.value) return
  const m = mode.value
  const message = restoreEffect(m, p.name, parts)
  const ok = await confirm(
    m === 'replace'
      ? { title: '用备份替换现有设置', message, danger: true, confirmText: '替换' }
      : { title: '把备份追加到现有设置', message, confirmText: '追加' },
  )
  if (!ok) return
  const r = await importer.run({ mode: m, file: p.file })
  if (!r.ok) return
  restored.value = { mode: m, fileName: p.name, value: r.value }
  picked.value = undefined
  emit('restored', r.value)
}

const rows = computed(() => (restored.value ? importRows(restored.value.value) : []))
const applyOutcome = computed(() => {
  const a = restored.value?.value.apply
  return a ? describeApply(a) : undefined
})
</script>

<template>
  <SettingsSection title="备份与恢复" description="把设置存成文件。" help="文件是 JSON。换设备或重装后用它恢复。">
    <div class="backup">
      <section class="wf-card backup__card" :aria-labelledby="exportTitleId">
        <header class="wf-card__header backup__head">
          <h3 :id="exportTitleId" class="wf-card__title">导出备份</h3>
        </header>
        <p class="wf-secondary backup__text">总是包含：{{ alwaysIncludedParts.join('、') }}；下面几项可选。</p>
        <fieldset class="backup__scope" :disabled="exporting">
          <legend class="wf-sr-only">可选包含</legend>
          <label v-for="p in optionalParts" :key="p.key" class="backup__check">
            <input v-model="scope[p.key]" type="checkbox" class="backup__checkbox" />
            <span class="backup__check-text">
              <span class="backup__check-label">{{ p.label }}</span>
              <span class="wf-field__hint">{{ p.description }}</span>
            </span>
          </label>
        </fieldset>
        <p class="wf-field__hint">
          备份文件含订阅地址等敏感内容，请妥善保管；不含访问密码、登录会话与内核管理接口密钥。
        </p>
        <div class="backup__actions">
          <button type="button" class="wf-btn wf-btn--primary" :disabled="exporting" @click="onExport">
            <LoaderCircle v-if="exporting" :size="16" class="backup__spin" aria-hidden="true" />
            <Download v-else :size="16" aria-hidden="true" />
            {{ exporting ? '导出中…' : '导出备份' }}
          </button>
        </div>
      </section>

      <section class="wf-card backup__card" :aria-labelledby="restoreTitleId">
        <header class="wf-card__header backup__head">
          <h3 :id="restoreTitleId" class="wf-card__title">从备份恢复</h3>
        </header>
        <p class="wf-secondary backup__text">选一份备份。检查后选择恢复方式。</p>
        <div class="backup__pick">
          <input
            ref="fileEl"
            type="file"
            accept=".json,application/json"
            class="backup__file"
            tabindex="-1"
            aria-hidden="true"
            @change="onPick"
          />
          <button
            type="button"
            class="wf-btn"
            :disabled="reading || importing"
            :aria-describedby="pickStatusId"
            @click="fileEl?.click()"
          >
            <LoaderCircle v-if="reading" :size="16" class="backup__spin" aria-hidden="true" />
            <FileUp v-else :size="16" aria-hidden="true" />
            {{ reading ? '正在读取…' : picked ? '换一个文件' : '选择备份文件' }}
          </button>
          <span :id="pickStatusId" class="backup__pick-status" role="status">
            <span v-if="pickError" class="wf-field__error">{{ pickError }}</span>
            <span v-else-if="picked" class="wf-secondary">已选「{{ picked.name }}」</span>
            <span v-else class="wf-muted">还没有选择文件。</span>
          </span>
        </div>

        <template v-if="picked">
          <dl class="backup__facts">
            <div class="backup__fact">
              <dt>文件</dt>
              <dd>{{ picked.name }} · {{ formatBytes(picked.size) }}</dd>
            </div>
            <div class="backup__fact">
              <dt>备份时间</dt>
              <dd class="wf-num">{{ formatDateTime(picked.file.createdAt) }}</dd>
            </div>
            <div class="backup__fact">
              <dt>格式</dt>
              <dd>
                <span class="wf-mono">{{ picked.file.format }}</span> · 版本 {{ picked.file.version }}
              </dd>
            </div>
            <div class="backup__fact backup__fact--wide">
              <dt>包含</dt>
              <dd>{{ pickedList }}</dd>
            </div>
          </dl>

          <ChoiceCards v-model="mode" legend="恢复方式" :options="modeOptions" :disabled="importing" />

          <div class="backup__actions">
            <button
              type="button"
              class="wf-btn"
              :class="mode === 'replace' ? 'wf-btn--danger' : 'wf-btn--primary'"
              :disabled="importing"
              @click="onRestore"
            >
              <LoaderCircle v-if="importing" :size="16" class="backup__spin" aria-hidden="true" />
              <Upload v-else :size="16" aria-hidden="true" />
              {{ importing ? '恢复中…' : `恢复备份（${modeInfo[mode].label}）` }}
            </button>
          </div>
        </template>

        <div v-if="importer.error.value" class="wf-banner wf-banner--danger" role="alert">
          恢复没有成功：{{ describeError(importer.error.value) }}
        </div>

        <section v-if="restored" class="backup__result" :aria-labelledby="resultTitleId">
          <h4 :id="resultTitleId" class="backup__result-title">
            已用「{{ restored.fileName }}」恢复（{{ modeInfo[restored.mode].label }}）
          </h4>
          <div v-if="rows.length" class="wf-table-wrap">
            <table class="wf-table wf-table--cards">
              <thead>
                <tr>
                  <th scope="col">部分</th>
                  <th scope="col" class="backup__num">导入</th>
                  <th scope="col" class="backup__num">跳过</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="r in rows" :key="r.key">
                  <td data-label="部分">{{ r.label }}</td>
                  <td class="backup__num wf-num" data-label="导入">{{ r.imported }}</td>
                  <td class="backup__num wf-num" data-label="跳过">{{ r.skipped }}</td>
                </tr>
              </tbody>
            </table>
          </div>
          <p v-else class="wf-muted">没有列出各部分的条数。</p>
          <p class="backup__apply">
            <span class="backup__apply-label">下发</span>
            <template v-if="applyOutcome">
              <span class="wf-tag" :class="`wf-tag--${applyOutcome.tone}`">{{ applyOutcome.title }}</span>
              <span class="wf-secondary">{{ applyOutcome.lines.join('，') }}</span>
            </template>
            <span v-else class="wf-muted">没有返回下发结果。</span>
          </p>
        </section>
      </section>
    </div>
  </SettingsSection>
</template>

<style scoped>
.backup {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: var(--wf-space-4);
  align-items: start;
}

.backup__card {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-3);
  min-width: 0;
}

.backup__head {
  margin-bottom: 0;
}

.backup__text {
  font-size: var(--wf-text-sm);
}

.backup__scope {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-2);
  min-width: 0;
  margin: 0;
  padding: 0;
  border: 0;
}

.backup__check {
  display: flex;
  align-items: flex-start;
  gap: var(--wf-space-2);
  cursor: pointer;
}

.backup__checkbox {
  flex: none;
  margin: var(--wf-space-1) 0 0;
  accent-color: var(--wf-accent);
}

.backup__check-text {
  display: flex;
  flex-direction: column;
  min-width: 0;
}

.backup__check-label {
  font-weight: var(--wf-weight-medium);
}

.backup__actions {
  display: flex;
  justify-content: flex-end;
}

.backup__pick {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--wf-space-2) var(--wf-space-3);
}

.backup__file {
  display: none;
}

.backup__pick-status {
  min-width: 0;
  font-size: var(--wf-text-sm);
  overflow-wrap: anywhere;
}

.backup__facts {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 10rem), 1fr));
  gap: var(--wf-space-2) var(--wf-space-4);
  margin: 0;
  padding: var(--wf-space-2) var(--wf-space-3);
  border-radius: var(--wf-radius-md);
  background: var(--wf-surface-2);
  font-size: var(--wf-text-sm);
}

.backup__fact {
  min-width: 0;
}

.backup__fact--wide {
  grid-column: 1 / -1;
}

.backup__fact dt {
  color: var(--wf-text-3);
  font-size: var(--wf-text-xs);
}

.backup__fact dd {
  margin: 0;
  overflow-wrap: anywhere;
}

.backup__result {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-2);
  padding-top: var(--wf-space-3);
  border-top: var(--wf-border-width) solid var(--wf-border);
}

.backup__result-title {
  font-size: var(--wf-text-sm);
  overflow-wrap: anywhere;
}

.backup__num {
  text-align: right;
}

.backup__apply {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--wf-space-1) var(--wf-space-2);
  font-size: var(--wf-text-sm);
}

.backup__apply-label {
  color: var(--wf-text-3);
}

.backup__spin {
  animation: backup-spin 0.9s linear infinite;
}

@keyframes backup-spin {
  to {
    transform: rotate(360deg);
  }
}

@media (min-width: 1024px) {
  .backup {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

@media (prefers-reduced-motion: reduce) {
  .backup__spin {
    animation: none;
  }
}
</style>
