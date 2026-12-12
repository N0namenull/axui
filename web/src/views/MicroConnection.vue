<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NInput, NSwitch, NAlert, useMessage } from 'naive-ui'
import { Plus, Trash2 } from '@lucide/vue'
import { store, targetLabel } from '../store'
import { api } from '../api'
import { removeConnection } from '../connectionDraft'
import { protocolOf } from '../conn'
import type { Connection } from '../types'

const { t } = useI18n()
const message = useMessage()
const cfg = computed(() => store.state.config!)
const connections = computed(() => cfg.value.connections ?? [])

const linkText = ref('')
const linkName = ref('')
const adding = ref(false)
const previewError = ref<string | null>(null)

async function addLink() {
  const link = linkText.value.trim()
  if (!link) return
  adding.value = true
  previewError.value = null
  try {
    const preview = await api.parseLink(link)
    // Keep references from groups, clients and DNS intact on replacement.
    const current = connections.value[0]
    const id = current?.id ?? 'vless-1'
    const name = linkName.value.trim() || preview.name || current?.name || id
    cfg.value.connections = [{ id, name, type: 'link', link, disabled: current?.disabled }]
    linkText.value = ''
    linkName.value = ''
  } catch (e) {
    previewError.value = e instanceof Error ? e.message : String(e)
  } finally {
    adding.value = false
  }
}

function toggle(c: Connection) {
  c.disabled = !c.disabled
}

function remove(c: Connection) {
  if (!removeConnection(cfg.value.connections ?? [], c.id)) {
    message.warning(t('conn.inUseDetour'))
    return
  }
}
</script>

<template>
  <div class="page">
    <h1>{{ t('nav.connections') }}</h1>
    <p class="hint">{{ t('conn.microIntro') }}</p>

    <div v-if="connections.length <= 1" class="import">
      <NInput v-model:value="linkName" :placeholder="t('conn.name')" class="name" />
      <NInput v-model:value="linkText" type="textarea" :placeholder="t('conn.microLinkPlaceholder')" :autosize="{ minRows: 3 }" />
      <NAlert v-if="previewError" type="error" class="pick">{{ previewError }}</NAlert>
      <NButton type="primary" :loading="adding" :disabled="!linkText.trim()" @click="addLink">
        <Plus :size="16" /> {{ t(connections.length ? 'conn.microReplace' : 'common.add') }}
      </NButton>
    </div>

    <div class="list">
      <div v-for="c in connections" :key="c.id" class="row">
        <div class="meta">
          <strong>{{ c.name || c.id }}</strong>
          <span class="proto">{{ protocolOf(c) }}</span>
          <span class="target">{{ targetLabel(c.id) }}</span>
        </div>
        <NSwitch :value="!c.disabled" @update:value="toggle(c)">
          <template #checked>{{ t('conn.on') }}</template>
          <template #unchecked>{{ t('conn.off') }}</template>
        </NSwitch>
        <NButton quaternary @click="remove(c)">
          <Trash2 :size="16" />
        </NButton>
      </div>
      <p v-if="!connections.length" class="empty">{{ t('conn.empty') }}</p>
    </div>
  </div>
</template>

<style scoped>
.page{padding:16px;max-width:760px}
.hint{color:var(--muted)}
.import{display:flex;flex-direction:column;gap:10px;margin:16px 0}
.name{max-width:320px}
.pick{margin:0}
.list{display:flex;flex-direction:column;gap:8px;margin-top:16px}
.row{display:flex;align-items:center;gap:12px;padding:10px 14px;border:1px solid var(--border);border-radius:10px;background:var(--surface)}
.meta{display:flex;flex-direction:column;flex:1}
.proto{color:var(--muted);font-size:12px}
.target{color:var(--muted);font-size:12px}
.empty{color:var(--muted)}
</style>