<template>
  <div class="config-page">
    <div class="page-actions">
      <el-button @click="loadItems" :loading="loading">Tải lại</el-button>
      <el-button type="primary" @click="openCreateDialog">Thêm từ khóa mới</el-button>
    </div>

    <el-alert
      type="success"
      :closable="false"
      show-icon
      style="margin-bottom: 16px;"
      title="Chế độ Cascade 2 tầng (ESP32 bắt tiền tố Hi/Hey/Hello/Okay -> VPS ChunkFormer xác thực tiếng Việt)"
      description="Chỉ cần thêm từ khóa bắt đầu bằng 'hi', 'hey', 'hello' hoặc 'okay' (VD: 'hi thằng em', 'hello thằng em', 'okay thằng em') và bật công tắc 'Bật' — có hiệu lực ngay sau 1 giây cho mọi robot mà KHÔNG cần train model hay nạp lại firmware!"
    />

    <el-card v-loading="loading">
      <el-table :data="items" stripe style="width: 100%;">
        <el-table-column prop="phrase" label="Từ khóa tiếng Việt" min-width="190">
          <template #default="{ row }">
            <strong>{{ row.phrase }}</strong>
            <div style="font-size: 12px; color: #909399;">slug: {{ row.slug }}</div>
          </template>
        </el-table-column>

        <el-table-column label="Trạng thái Cascade" width="195">
          <template #default="{ row }">
            <el-space direction="vertical" :size="4" alignment="flex-start">
              <el-tag v-if="row.enabled && hasValidCascadePrefix(row.phrase)" type="success" effect="dark">
                Hoạt động ngay (VPS)
              </el-tag>
              <el-tag v-else-if="row.enabled" type="warning">
                Thiếu tiền tố Hi/Hello/Okay
              </el-tag>
              <el-tag v-else type="info">
                Đang tắt
              </el-tag>
              <el-tag v-if="row.status === 'ready'" type="primary" size="small" plain>
                Có file .tflite
              </el-tag>
            </el-space>
          </template>
        </el-table-column>

        <el-table-column prop="notes" label="Ghi chú" min-width="200" show-overflow-tooltip>
          <template #default="{ row }">
            <span v-if="row.notes">{{ row.notes }}</span>
            <span v-else style="color: #c0c4cc;">—</span>
          </template>
        </el-table-column>

        <el-table-column label="Bật" width="80">
          <template #default="{ row }">
            <el-switch
              v-model="row.enabled"
              @change="(val) => toggleEnabled(row, val)"
            />
          </template>
        </el-table-column>

        <el-table-column label="Thao tác" min-width="200" fixed="right">
          <template #default="{ row }">
            <el-space wrap>
              <el-button size="small" type="primary" plain @click="openEditDialog(row)">
                Sửa
              </el-button>
              <el-button size="small" type="danger" plain @click="deleteItem(row)">
                Xóa
              </el-button>
              <el-dropdown trigger="click">
                <el-button size="small">Nâng cao (.tflite)</el-button>
                <template #dropdown>
                  <el-dropdown-menu>
                    <el-dropdown-item @click="downloadNotebook(row)">Tải Notebook Colab</el-dropdown-item>
                    <el-dropdown-item @click="triggerUpload(row)">Upload .tflite</el-dropdown-item>
                    <el-dropdown-item v-if="row.status === 'ready'" @click="pushToRobots(row)">Đẩy .tflite xuống robot</el-dropdown-item>
                    <el-dropdown-item v-if="row.status === 'ready'" @click="downloadModel(row)">Tải .tflite</el-dropdown-item>
                    <el-dropdown-item @click="downloadManifest(row)">Tải .json</el-dropdown-item>
                  </el-dropdown-menu>
                </template>
              </el-dropdown>
            </el-space>
          </template>
        </el-table-column>
      </el-table>
    </el-card>

    <input
      ref="fileInputRef"
      type="file"
      accept=".tflite"
      style="display: none;"
      @change="handleFileSelected"
    />

    <el-dialog
      v-model="dialogVisible"
      :title="editingId ? 'Sửa từ khóa đánh thức' : 'Thêm từ khóa đánh thức mới'"
      width="560px"
    >
      <el-form ref="formRef" :model="form" :rules="rules" label-width="160px">
        <el-form-item label="Từ khóa tiếng Việt" prop="phrase">
          <el-input
            v-model="form.phrase"
            placeholder="VD: hi thằng em, hello thằng em, okay thằng em..."
          />
          <div v-if="form.phrase.trim() && !hasValidCascadePrefix(form.phrase)" class="form-warn">
            Lưu ý: Chế độ Cascade trên ESP32 yêu cầu từ khóa bắt đầu bằng tiền tố <strong>hi</strong>, <strong>hey</strong>, <strong>hello</strong> hoặc <strong>okay</strong> (VD: "hi thằng em").
          </div>
        </el-form-item>

        <el-form-item v-if="!editingId" label="Mã file (Slug)">
          <el-input
            v-model="form.slug"
            placeholder="Để trống để tự tạo từ từ khóa (VD: chao_thang_em)"
          />
        </el-form-item>

        <el-form-item label="Từ gần âm chống nhầm">
          <el-input
            v-model="form.hard_negatives"
            type="textarea"
            :rows="3"
            placeholder="Cách nhau bằng dấu phẩy. VD: chào em, chào anh, thằng bé, thắng em"
          />
          <div class="form-help">
            Notebook Colab sẽ tự sinh mẫu Hard-Negative cho các cụm từ này để ép model không tỉnh nhầm.
          </div>
        </el-form-item>

        <el-form-item label="Ngưỡng probability_cutoff">
          <el-input-number
            v-model="form.probability_cutoff"
            :min="0.5"
            :max="0.99"
            :step="0.01"
            :precision="2"
            style="width: 100%;"
          />
          <div class="form-help">
            Khuyến nghị: 0.85–0.88 cho cụm 3 âm tiết; 0.90–0.94 cho cụm 2 âm tiết.
          </div>
        </el-form-item>

        <el-form-item label="Sliding window size">
          <el-input-number
            v-model="form.sliding_window_size"
            :min="2"
            :max="15"
            :step="1"
            style="width: 100%;"
          />
        </el-form-item>

        <el-form-item label="Ghi chú">
          <el-input v-model="form.notes" type="textarea" :rows="2" />
        </el-form-item>
      </el-form>

      <template #footer>
        <el-button @click="dialogVisible = false">Hủy</el-button>
        <el-button type="primary" :loading="saving" @click="submitForm">
          {{ editingId ? 'Lưu thay đổi' : 'Tạo từ khóa' }}
        </el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup>
import { computed, onMounted, reactive, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import api from '../../utils/api'

const loading = ref(false)
const saving = ref(false)
const items = ref([])
const dialogVisible = ref(false)
const editingId = ref(null)
const formRef = ref()
const fileInputRef = ref()
const uploadingRow = ref(null)
const pushingId = ref(null)

const form = reactive({
  phrase: '',
  slug: '',
  hard_negatives: '',
  probability_cutoff: 0.88,
  sliding_window_size: 5,
  notes: ''
})

const rules = {
  phrase: [{ required: true, message: 'Vui lòng nhập từ khóa tiếng Việt', trigger: 'blur' }]
}

const hasValidCascadePrefix = (phrase) => {
  const first = (phrase || '').trim().toLowerCase().split(/\s+/)[0] || ''
  return ['hi', 'hey', 'hello', 'okay', 'ok'].includes(first)
}

const isShortPhrase = computed(() => {
  const words = form.phrase.trim().split(/\s+/).filter(Boolean)
  return words.length > 0 && words.length <= 2
})

const formatBytes = (bytes) => {
  if (!bytes) return '0 B'
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(2)} MB`
}

const loadItems = async () => {
  loading.value = true
  try {
    const res = await api.get('/admin/wake-words')
    items.value = res.data?.data || []
  } catch (err) {
    ElMessage.error('Không tải được danh sách từ khóa đánh thức')
    console.error(err)
  } finally {
    loading.value = false
  }
}

const openCreateDialog = () => {
  editingId.value = null
  form.phrase = ''
  form.slug = ''
  form.hard_negatives = ''
  form.probability_cutoff = 0.88
  form.sliding_window_size = 5
  form.notes = ''
  dialogVisible.value = true
}

const openEditDialog = (row) => {
  editingId.value = row.id
  form.phrase = row.phrase
  form.slug = row.slug
  form.hard_negatives = row.hard_negatives || ''
  form.probability_cutoff = Number(row.probability_cutoff || 0.88)
  form.sliding_window_size = Number(row.sliding_window_size || 5)
  form.notes = row.notes || ''
  dialogVisible.value = true
}

const submitForm = async () => {
  if (!formRef.value) return
  try {
    await formRef.value.validate()
  } catch {
    return
  }

  saving.value = true
  try {
    if (editingId.value) {
      await api.put(`/admin/wake-words/${editingId.value}`, {
        phrase: form.phrase,
        hard_negatives: form.hard_negatives,
        probability_cutoff: form.probability_cutoff,
        sliding_window_size: form.sliding_window_size,
        notes: form.notes
      })
      ElMessage.success('Đã cập nhật từ khóa')
    } else {
      await api.post('/admin/wake-words', {
        phrase: form.phrase,
        slug: form.slug,
        hard_negatives: form.hard_negatives,
        probability_cutoff: form.probability_cutoff,
        sliding_window_size: form.sliding_window_size,
        notes: form.notes
      })
      ElMessage.success('Đã tạo từ khóa mới')
    }
    dialogVisible.value = false
    await loadItems()
  } catch (err) {
    ElMessage.error(err?.response?.data?.error || 'Lưu từ khóa thất bại')
  } finally {
    saving.value = false
  }
}

const toggleEnabled = async (row, val) => {
  try {
    await api.put(`/admin/wake-words/${row.id}`, { enabled: val })
    ElMessage.success(val ? 'Đã bật từ khóa' : 'Đã tắt từ khóa')
  } catch (err) {
    row.enabled = !val
    ElMessage.error('Không cập nhật được trạng thái')
  }
}

const deleteItem = async (row) => {
  try {
    await ElMessageBox.confirm(
      `Bạn có chắc muốn xóa từ khóa "${row.phrase}"?`,
      'Xác nhận xóa',
      { type: 'warning', confirmButtonText: 'Xóa', cancelButtonText: 'Hủy' }
    )
    await api.delete(`/admin/wake-words/${row.id}`)
    ElMessage.success('Đã xóa từ khóa')
    await loadItems()
  } catch (err) {
    if (err !== 'cancel') {
      ElMessage.error(err?.response?.data?.error || 'Xóa thất bại')
    }
  }
}

const downloadBlob = async (url, fallbackFilename) => {
  try {
    const res = await api.get(url, { responseType: 'blob' })
    const blob = new Blob([res.data])
    const link = document.createElement('a')
    link.href = window.URL.createObjectURL(blob)
    link.download = fallbackFilename
    document.body.appendChild(link)
    link.click()
    document.body.removeChild(link)
    window.URL.revokeObjectURL(link.href)
  } catch (err) {
    ElMessage.error('Tải file thất bại')
    console.error(err)
  }
}

const downloadNotebook = (row) => {
  downloadBlob(`/admin/wake-words/${row.id}/notebook`, `train_${row.slug}_microwakeword.ipynb`)
}

const downloadModel = (row) => {
  downloadBlob(`/admin/wake-words/${row.id}/model`, row.model_file_name || `${row.slug}.tflite`)
}

const downloadManifest = (row) => {
  downloadBlob(`/admin/wake-words/${row.id}/manifest`, `${row.slug}.json`)
}

const triggerUpload = (row) => {
  uploadingRow.value = row
  if (fileInputRef.value) {
    fileInputRef.value.value = ''
    fileInputRef.value.click()
  }
}

const activateItem = async (row) => {
  try {
    const res = await api.post(`/admin/wake-words/${row.id}/activate`)
    ElMessage.success(res.data?.message || 'Đã kích hoạt từ khóa OTA')
    await loadItems()
  } catch (err) {
    ElMessage.error(err?.response?.data?.error || 'Kích hoạt thất bại')
  }
}

const pushToRobots = async (row) => {
  pushingId.value = row.id
  try {
    const res = await api.post(`/admin/wake-words/${row.id}/push`, {})
    ElMessage.success(res.data?.message || 'Đã đẩy lệnh cập nhật xuống robot')
    await loadItems()
  } catch (err) {
    ElMessage.error(err?.response?.data?.error || 'Đẩy xuống robot thất bại')
  } finally {
    pushingId.value = null
  }
}

const handleFileSelected = async (event) => {
  const file = event.target.files?.[0]
  if (!file || !uploadingRow.value) return
  const formData = new FormData()
  formData.append('file', file)
  try {
    await api.post(`/admin/wake-words/${uploadingRow.value.id}/model`, formData, {
      headers: { 'Content-Type': 'multipart/form-data' }
    })
    ElMessage.success(`Đã tải lên ${file.name} thành công`)
    await loadItems()
  } catch (err) {
    ElMessage.error(err?.response?.data?.error || 'Upload file .tflite thất bại')
  } finally {
    uploadingRow.value = null
  }
}

onMounted(() => {
  loadItems()
})
</script>

<style scoped>
.config-page {
  padding: 20px;
  background: white;
  border-radius: 8px;
  box-shadow: 0 2px 4px rgba(0, 0, 0, 0.1);
}
.page-actions {
  display: flex;
  justify-content: flex-end;
  gap: 10px;
  margin-bottom: 16px;
}
.form-help {
  margin-top: 6px;
  font-size: 12px;
  line-height: 1.5;
  color: #909399;
}
.form-warn {
  margin-top: 6px;
  font-size: 12px;
  line-height: 1.5;
  color: #e6a23c;
}
</style>
