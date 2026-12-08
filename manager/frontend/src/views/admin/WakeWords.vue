<template>
  <div class="config-page">
    <div class="page-actions">
      <el-button @click="loadItems" :loading="loading">Tải lại</el-button>
      <el-button type="primary" @click="openCreateDialog">Thêm từ khóa mới</el-button>
    </div>

    <el-alert
      type="info"
      :closable="false"
      show-icon
      style="margin-bottom: 16px;"
      title="Quy trình tạo từ khóa đánh thức tiếng Việt (ESP-SR AFE + microWakeWord)"
      description="Bước 1: Thêm từ khóa tiếng Việt cần dùng (ưu tiên cụm 3 âm tiết để tránh tỉnh nhầm). Bước 2: Bấm 'Tải Notebook Colab' rồi mở trên Google Colab (T4 GPU miễn phí) và chọn Run All (~30 phút). Bước 3: Tải file .tflite nhận được lên lại mục này để lưu trữ và sẵn sàng nạp vào firmware ESP32-S3."
    />

    <el-card v-loading="loading">
      <el-table :data="items" stripe style="width: 100%;">
        <el-table-column prop="phrase" label="Từ khóa tiếng Việt" min-width="170">
          <template #default="{ row }">
            <strong>{{ row.phrase }}</strong>
            <div style="font-size: 12px; color: #909399;">slug: {{ row.slug }}</div>
          </template>
        </el-table-column>

        <el-table-column label="Trạng thái" width="160">
          <template #default="{ row }">
            <el-space direction="vertical" :size="4" alignment="flex-start">
              <el-tag :type="row.status === 'ready' ? 'success' : 'warning'">
                {{ row.status === 'ready' ? 'Đã có model' : 'Chưa train' }}
              </el-tag>
              <el-tag v-if="row.is_active" type="primary" effect="dark" size="small">
                Đang dùng trên robot
              </el-tag>
            </el-space>
          </template>
        </el-table-column>

        <el-table-column label="Ngưỡng nhận diện" width="170">
          <template #default="{ row }">
            <div>cutoff: <code>{{ Number(row.probability_cutoff).toFixed(2) }}</code></div>
            <div style="font-size: 12px; color: #909399;">window: {{ row.sliding_window_size }} frame</div>
          </template>
        </el-table-column>

        <el-table-column label="File .tflite" min-width="170">
          <template #default="{ row }">
            <template v-if="row.model_file_name">
              <div><code>{{ row.model_file_name }}</code></div>
              <div style="font-size: 12px; color: #909399;">{{ formatBytes(row.model_file_size) }}</div>
            </template>
            <span v-else style="color: #c0c4cc;">Chưa tải lên</span>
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

        <el-table-column label="Thao tác" min-width="430" fixed="right">
          <template #default="{ row }">
            <el-space wrap>
              <el-button size="small" type="primary" plain @click="downloadNotebook(row)">
                Tải Notebook Colab
              </el-button>
              <el-button size="small" type="success" plain @click="triggerUpload(row)">
                Upload .tflite
              </el-button>
              <el-button
                v-if="row.status === 'ready'"
                size="small"
                type="warning"
                :loading="pushingId === row.id"
                @click="pushToRobots(row)"
              >
                Đẩy xuống robot ngay
              </el-button>
              <el-button
                v-if="row.status === 'ready' && !row.is_active"
                size="small"
                type="primary"
                @click="activateItem(row)"
              >
                Kích hoạt OTA
              </el-button>
              <el-button
                v-if="row.status === 'ready'"
                size="small"
                @click="downloadModel(row)"
              >
                Tải .tflite
              </el-button>
              <el-button size="small" @click="downloadManifest(row)">
                Tải .json
              </el-button>
              <el-button size="small" @click="openEditDialog(row)">
                Sửa
              </el-button>
              <el-button size="small" type="danger" plain @click="deleteItem(row)">
                Xóa
              </el-button>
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
            placeholder="VD: chào thằng em, thằng em ơi, tiểu trí ơi..."
          />
          <div v-if="isShortPhrase" class="form-warn">
            Lưu ý: Từ khóa 1–2 âm tiết rất dễ tỉnh nhầm khi có tiếng TV/hội thoại. Nên đặt ngưỡng cutoff &ge; 0.90 hoặc thêm thành cụm 3 âm tiết.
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
