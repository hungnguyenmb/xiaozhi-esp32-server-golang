<template>
  <div class="voice-picker">
    <!-- Selected Voice Summary Card -->
    <div class="selected-voice-card">
      <div class="selected-voice-info">
        <div class="selected-voice-title-row">
          <span class="selected-voice-name">
            {{ selectedVoiceObj?.label || modelValue || 'Chưa chọn giọng nói' }}
          </span>
          <el-tag v-if="selectedVoiceObj?.gender" size="small" :type="selectedVoiceObj.gender === 'female' ? 'danger' : 'primary'" effect="light">
            {{ formatGender(selectedVoiceObj.gender) }}
          </el-tag>
          <el-tag v-if="selectedVoiceObj?.region" size="small" type="info" effect="plain">
            {{ formatRegion(selectedVoiceObj.region) }}
          </el-tag>
        </div>
        <div v-if="selectedVoiceObj?.description" class="selected-voice-desc">
          {{ selectedVoiceObj.description }}
        </div>
        <div v-else-if="modelValue" class="selected-voice-code">
          Mã giọng: <code>{{ modelValue }}</code>
        </div>
      </div>

      <div class="selected-voice-actions">
        <el-button
          v-if="canPreview && modelValue"
          :type="playingVoice === modelValue ? 'warning' : 'primary'"
          plain
          :loading="loadingVoice === modelValue"
          @click="togglePreview(modelValue)"
        >
          <el-icon v-if="loadingVoice !== modelValue" style="margin-right: 4px">
            <VideoPause v-if="playingVoice === modelValue" />
            <VideoPlay v-else />
          </el-icon>
          <span>{{ playingVoice === modelValue ? 'Dừng' : 'Nghe thử' }}</span>
        </el-button>
        <el-button type="primary" @click="openPicker">
          {{ isOpen && !isMobile ? 'Thu gọn danh sách' : 'Chọn giọng khác' }}
        </el-button>
      </div>
    </div>

    <!-- Desktop / Tablet Inline Expandable Browser -->
    <div v-if="isOpen && !isMobile" class="voice-browser-inline" v-loading="loading">
      <div class="voice-filters">
        <el-input
          v-model="searchQuery"
          placeholder="Tìm theo tên hoặc phong cách (VD: ngọt ngào, review, vui nhộn...)"
          clearable
          class="voice-search-input"
        />
        <div class="filter-pills-row">
          <div class="filter-group">
            <span class="filter-label">Giới tính:</span>
            <button
              v-for="g in genderOptions"
              :key="g.value"
              type="button"
              class="filter-pill"
              :class="{ active: genderFilter === g.value }"
              @click="genderFilter = g.value"
            >
              {{ g.label }}
            </button>
          </div>
          <div class="filter-group">
            <span class="filter-label">Vùng miền:</span>
            <button
              v-for="r in regionOptions"
              :key="r.value"
              type="button"
              class="filter-pill"
              :class="{ active: regionFilter === r.value }"
              @click="regionFilter = r.value"
            >
              {{ r.label }}
            </button>
          </div>
          <span class="voice-count">
            {{ filteredVoices.length }} / {{ voices.length }} giọng
          </span>
        </div>
      </div>

      <div v-if="pagedVoices.length" class="voice-grid">
        <div
          v-for="v in pagedVoices"
          :key="v.value"
          class="voice-card"
          :class="{ selected: modelValue === v.value }"
          @click="selectVoice(v.value)"
        >
          <div class="voice-card-header">
            <div class="voice-card-name">{{ v.label || v.value }}</div>
            <el-icon v-if="modelValue === v.value" class="voice-card-check"><Check /></el-icon>
          </div>
          <div class="voice-card-tags">
            <el-tag v-if="v.gender" size="small" :type="v.gender === 'female' ? 'danger' : 'primary'" effect="light">
              {{ formatGender(v.gender) }}
            </el-tag>
            <el-tag v-if="v.region" size="small" type="info" effect="plain">
              {{ formatRegion(v.region) }}
            </el-tag>
          </div>
          <div v-if="v.description" class="voice-card-desc">{{ v.description }}</div>
          <div class="voice-card-footer">
            <span class="voice-card-slug">{{ v.value }}</span>
            <el-button
              v-if="canPreview"
              size="small"
              :type="playingVoice === v.value ? 'warning' : 'primary'"
              plain
              :loading="loadingVoice === v.value"
              @click.stop="togglePreview(v.value)"
            >
              <el-icon v-if="loadingVoice !== v.value" style="margin-right: 3px">
                <VideoPause v-if="playingVoice === v.value" />
                <VideoPlay v-else />
              </el-icon>
              <span>{{ playingVoice === v.value ? 'Dừng' : 'Nghe' }}</span>
            </el-button>
          </div>
        </div>
      </div>

      <el-empty v-else description="Không tìm thấy giọng nói phù hợp" :image-size="60" />

      <div v-if="hasMore" class="load-more-row">
        <el-button plain @click="visibleLimit += PAGE_SIZE">
          Xem thêm ({{ filteredVoices.length - pagedVoices.length }} giọng nữa)
        </el-button>
      </div>
    </div>

    <!-- Mobile Full-Height Bottom Drawer -->
    <el-drawer
      v-model="mobileDrawerOpen"
      direction="btt"
      size="88%"
      title="Chọn giọng nói cho robot"
      append-to-body
      class="voice-mobile-drawer"
    >
      <div class="mobile-drawer-body" v-loading="loading">
        <div class="mobile-sticky-filters">
          <el-input
            v-model="searchQuery"
            placeholder="Tìm tên giọng hoặc phong cách..."
            clearable
            size="large"
          />
          <div class="mobile-pills-scroll">
            <button
              v-for="g in genderOptions"
              :key="'mg-' + g.value"
              type="button"
              class="filter-pill"
              :class="{ active: genderFilter === g.value }"
              @click="genderFilter = g.value"
            >
              {{ g.label }}
            </button>
            <span class="pill-divider" />
            <button
              v-for="r in regionOptions"
              :key="'mr-' + r.value"
              type="button"
              class="filter-pill"
              :class="{ active: regionFilter === r.value }"
              @click="regionFilter = r.value"
            >
              {{ r.label }}
            </button>
          </div>
          <div class="mobile-count-line">
            Hiển thị {{ filteredVoices.length }} / {{ voices.length }} giọng
          </div>
        </div>

        <div class="mobile-voice-list">
          <div
            v-for="v in pagedVoices"
            :key="'m-' + v.value"
            class="voice-card mobile-card"
            :class="{ selected: modelValue === v.value }"
            @click="selectVoiceAndClose(v.value)"
          >
            <div class="voice-card-header">
              <div class="voice-card-name">{{ v.label || v.value }}</div>
              <el-icon v-if="modelValue === v.value" class="voice-card-check"><Check /></el-icon>
            </div>
            <div class="voice-card-tags">
              <el-tag v-if="v.gender" size="small" :type="v.gender === 'female' ? 'danger' : 'primary'" effect="light">
                {{ formatGender(v.gender) }}
              </el-tag>
              <el-tag v-if="v.region" size="small" type="info" effect="plain">
                {{ formatRegion(v.region) }}
              </el-tag>
            </div>
            <div v-if="v.description" class="voice-card-desc">{{ v.description }}</div>
            <div class="voice-card-footer">
              <span class="voice-card-slug">{{ v.value }}</span>
              <el-button
                v-if="canPreview"
                size="default"
                :type="playingVoice === v.value ? 'warning' : 'primary'"
                plain
                :loading="loadingVoice === v.value"
                @click.stop="togglePreview(v.value)"
              >
                <el-icon v-if="loadingVoice !== v.value" style="margin-right: 4px">
                  <VideoPause v-if="playingVoice === v.value" />
                  <VideoPlay v-else />
                </el-icon>
                <span>{{ playingVoice === v.value ? 'Dừng' : 'Nghe thử' }}</span>
              </el-button>
            </div>
          </div>

          <el-empty v-if="!pagedVoices.length" description="Không tìm thấy giọng nói phù hợp" :image-size="60" />

          <div v-if="hasMore" class="load-more-row">
            <el-button plain size="large" style="width: 100%;" @click="visibleLimit += PAGE_SIZE">
              Xem thêm ({{ filteredVoices.length - pagedVoices.length }} giọng nữa)
            </el-button>
          </div>
        </div>
      </div>
    </el-drawer>
  </div>
</template>

<script setup>
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { Check, VideoPause, VideoPlay } from '@element-plus/icons-vue'
import { ElMessage } from 'element-plus'
import api from '@/utils/api'
import { extractPreviewError, supportsVoicePreview } from './voicePreview'

const PAGE_SIZE = 24
const DEFAULT_PREVIEW_TEXT = 'Xin chào, đây là giọng nói của mình, rất vui được trò chuyện cùng bạn.'

const props = defineProps({
  modelValue: { type: String, default: '' },
  voices: { type: Array, default: () => [] },
  loading: { type: Boolean, default: false },
  provider: { type: String, default: 'openai' },
  configId: { type: String, default: '' },
  instruction: { type: String, default: '' },
  isAdmin: { type: Boolean, default: false }
})

const emit = defineEmits(['update:modelValue'])

const isOpen = ref(false)
const mobileDrawerOpen = ref(false)
const isMobile = ref(false)
const searchQuery = ref('')
const genderFilter = ref('all')
const regionFilter = ref('all')
const visibleLimit = ref(PAGE_SIZE)

const playingVoice = ref('')
const loadingVoice = ref('')
let currentAudio = null
let currentAudioUrl = ''
let abortController = null

const genderOptions = [
  { value: 'all', label: 'Tất cả' },
  { value: 'female', label: 'Nữ' },
  { value: 'male', label: 'Nam' }
]

const regionOptions = [
  { value: 'all', label: 'Tất cả' },
  { value: 'north', label: 'Miền Bắc' },
  { value: 'central', label: 'Miền Trung' },
  { value: 'south', label: 'Miền Nam' }
]

const canPreview = computed(() => supportsVoicePreview(props.provider))

const normalizeText = (str) => {
  return String(str || '')
    .toLowerCase()
    .normalize('NFD')
    .replace(/[\u0300-\u036f]/g, '')
    .replace(/đ/g, 'd')
    .trim()
}

const formatGender = (g) => {
  if (g === 'female') return 'Nữ'
  if (g === 'male') return 'Nam'
  return g
}

const formatRegion = (r) => {
  if (r === 'north') return 'Miền Bắc'
  if (r === 'central') return 'Miền Trung'
  if (r === 'south') return 'Miền Nam'
  return r
}

const selectedVoiceObj = computed(() => {
  const val = String(props.modelValue || '').trim()
  if (!val) return null
  return props.voices.find((v) => v.value === val) || null
})

const filteredVoices = computed(() => {
  const q = normalizeText(searchQuery.value)
  return props.voices.filter((v) => {
    if (genderFilter.value !== 'all' && v.gender !== genderFilter.value) {
      return false
    }
    if (regionFilter.value !== 'all' && v.region !== regionFilter.value) {
      return false
    }
    if (!q) return true
    const haystack = normalizeText(`${v.label || ''} ${v.value || ''} ${v.description || ''}`)
    return haystack.includes(q)
  })
})

const pagedVoices = computed(() => filteredVoices.value.slice(0, visibleLimit.value))
const hasMore = computed(() => filteredVoices.value.length > pagedVoices.value.length)

watch([searchQuery, genderFilter, regionFilter], () => {
  visibleLimit.value = PAGE_SIZE
})

const updateViewport = () => {
  isMobile.value = window.innerWidth < 768
}

const openPicker = () => {
  if (isMobile.value) {
    mobileDrawerOpen.value = true
  } else {
    isOpen.value = !isOpen.value
  }
}

const selectVoice = (val) => {
  emit('update:modelValue', val)
}

const selectVoiceAndClose = (val) => {
  emit('update:modelValue', val)
  mobileDrawerOpen.value = false
}

const stopAudio = () => {
  if (abortController) {
    abortController.abort()
    abortController = null
  }
  if (currentAudio) {
    currentAudio.pause()
    currentAudio.currentTime = 0
    currentAudio = null
  }
  if (currentAudioUrl) {
    URL.revokeObjectURL(currentAudioUrl)
    currentAudioUrl = ''
  }
  playingVoice.value = ''
  loadingVoice.value = ''
}

const togglePreview = async (voiceId) => {
  if (!voiceId) return
  if (playingVoice.value === voiceId) {
    stopAudio()
    return
  }

  stopAudio()
  loadingVoice.value = voiceId
  const ctrl = new AbortController()
  abortController = ctrl

  try {
    const endpoint = props.isAdmin ? '/admin/tts/preview' : '/user/tts/preview'
    const res = await api.post(
      endpoint,
      {
        provider: props.provider,
        config_id: props.configId,
        voice: voiceId,
        instruction: props.instruction,
        text: DEFAULT_PREVIEW_TEXT
      },
      {
        responseType: 'blob',
        timeout: 30000,
        signal: ctrl.signal
      }
    )

    if (ctrl.signal.aborted) return

    const blob = new Blob([res.data], { type: res.headers['content-type'] || 'audio/mpeg' })
    const url = URL.createObjectURL(blob)
    currentAudioUrl = url
    const audio = new Audio(url)
    currentAudio = audio
    loadingVoice.value = ''
    playingVoice.value = voiceId

    audio.onended = () => {
      if (currentAudio === audio) stopAudio()
    }
    audio.onerror = () => {
      if (currentAudio === audio) stopAudio()
      ElMessage.error('Không phát được âm thanh nghe thử')
    }
    await audio.play()
  } catch (err) {
    if (err?.name === 'CanceledError' || err?.code === 'ERR_CANCELED') return
    stopAudio()
    ElMessage.error(await extractPreviewError(err))
  }
}

onMounted(() => {
  updateViewport()
  window.addEventListener('resize', updateViewport)
})

onBeforeUnmount(() => {
  window.removeEventListener('resize', updateViewport)
  stopAudio()
})
</script>

<style scoped>
.voice-picker {
  width: 100%;
}

.selected-voice-card {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 12px 14px;
  border: 1px solid #dcdfe6;
  border-radius: 10px;
  background: #f8fafc;
}

.selected-voice-info {
  min-width: 0;
  flex: 1;
}

.selected-voice-title-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.selected-voice-name {
  font-size: 15px;
  font-weight: 600;
  color: #1f2937;
}

.selected-voice-desc {
  margin-top: 4px;
  font-size: 12px;
  color: #606266;
  line-height: 1.4;
}

.selected-voice-code {
  margin-top: 4px;
  font-size: 12px;
  color: #909399;
}

.selected-voice-actions {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-shrink: 0;
}

.voice-browser-inline {
  margin-top: 12px;
  padding: 14px;
  border: 1px solid #e4e7ed;
  border-radius: 10px;
  background: #ffffff;
}

.voice-filters {
  display: flex;
  flex-direction: column;
  gap: 10px;
  margin-bottom: 14px;
}

.filter-pills-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 10px 16px;
}

.filter-group {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.filter-label {
  font-size: 12px;
  color: #606266;
  font-weight: 500;
}

.filter-pill {
  border: 1px solid #dcdfe6;
  background: #fff;
  color: #606266;
  border-radius: 999px;
  padding: 5px 12px;
  font-size: 12px;
  cursor: pointer;
  transition: all 0.15s ease;
  white-space: nowrap;
}

.filter-pill:hover {
  border-color: #409eff;
  color: #409eff;
}

.filter-pill.active {
  background: #409eff;
  border-color: #409eff;
  color: #fff;
  font-weight: 500;
}

.voice-count {
  margin-left: auto;
  font-size: 12px;
  color: #909399;
}

.voice-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 10px;
  max-height: 460px;
  overflow-y: auto;
  padding-right: 4px;
}

.voice-card {
  display: flex;
  flex-direction: column;
  gap: 6px;
  padding: 12px;
  border: 1px solid #e4e7ed;
  border-radius: 10px;
  background: #fff;
  cursor: pointer;
  transition: border-color 0.15s ease, box-shadow 0.15s ease, background 0.15s ease;
}

.voice-card:hover {
  border-color: #79bbff;
  box-shadow: 0 2px 8px rgba(64, 158, 255, 0.12);
}

.voice-card.selected {
  border-color: #409eff;
  background: #ecf5ff;
}

.voice-card-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
}

.voice-card-name {
  font-size: 14px;
  font-weight: 600;
  color: #303133;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.voice-card-check {
  color: #409eff;
  font-size: 16px;
  flex-shrink: 0;
}

.voice-card-tags {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
}

.voice-card-desc {
  font-size: 12px;
  color: #606266;
  line-height: 1.4;
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
  min-height: 33px;
}

.voice-card-footer {
  margin-top: auto;
  padding-top: 6px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.voice-card-slug {
  font-size: 11px;
  color: #909399;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.load-more-row {
  margin-top: 12px;
  text-align: center;
}

/* Tablet (640px - 1024px): 2 columns */
@media (max-width: 1024px) {
  .voice-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

/* Mobile (< 768px) */
@media (max-width: 767px) {
  .selected-voice-card {
    flex-direction: column;
    align-items: stretch;
  }

  .selected-voice-actions {
    width: 100%;
    display: grid;
    grid-template-columns: 1fr 1fr;
  }

  .selected-voice-actions :deep(.el-button) {
    min-height: 42px;
    margin-left: 0;
  }
}

.mobile-drawer-body {
  display: flex;
  flex-direction: column;
  height: 100%;
}

.mobile-sticky-filters {
  position: sticky;
  top: 0;
  z-index: 5;
  background: #fff;
  padding-bottom: 10px;
  border-bottom: 1px solid #ebeef5;
}

.mobile-pills-scroll {
  display: flex;
  align-items: center;
  gap: 6px;
  overflow-x: auto;
  padding: 10px 0 4px;
  -webkit-overflow-scrolling: touch;
}

.pill-divider {
  width: 1px;
  height: 18px;
  background: #dcdfe6;
  flex-shrink: 0;
  margin: 0 2px;
}

.mobile-count-line {
  font-size: 12px;
  color: #909399;
  margin-top: 4px;
}

.mobile-voice-list {
  flex: 1;
  overflow-y: auto;
  padding: 10px 0 20px;
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.mobile-card {
  padding: 14px;
}
</style>
