<template>
  <el-dialog
    v-model="open"
    :title="$t('subscriptionSources.title') + ' · ' + accountName"
    width="min(900px, calc(100vw - 24px))"
    append-to-body
    :close-on-click-modal="false"
    :close-on-press-escape="!busy"
    :show-close="!busy"
    @closed="emit('closed')"
  >
    <div class="node-management">
      <section>
        <header class="section-heading">
          <h3>{{ $t("subscriptionSources.sources") }}</h3>
          <el-button
            type="primary"
            :disabled="loading || busy || editing"
            @click="startEditing()"
          >
            {{ $t("subscriptionSources.add") }}
          </el-button>
        </header>

        <el-form
          v-if="editing"
          class="source-form"
          label-position="top"
          autocomplete="off"
          @submit.prevent="save"
        >
          <el-form-item :label="$t('subscriptionSources.name')">
            <el-input
              v-model="draft.name"
              name="subscription-source-alias"
              autocomplete="off"
              :placeholder="$t('subscriptionSources.namePlaceholder')"
              :disabled="busy"
              maxlength="64"
            />
          </el-form-item>
          <el-form-item :label="$t('subscriptionSources.url')">
            <el-input
              v-model="draft.url"
              name="subscription-source-url"
              type="text"
              inputmode="url"
              maxlength="2048"
              autocomplete="off"
              placeholder="https://"
              :disabled="busy"
            />
          </el-form-item>
          <el-button
            type="primary"
            native-type="submit"
            :loading="busy"
            :disabled="!draft.url.trim()"
          >
            {{ $t("common.confirm") }}
          </el-button>
          <el-button :disabled="busy" @click="finishEditing">
            {{ $t("common.cancel") }}
          </el-button>
        </el-form>

        <el-table
          v-loading="loading"
          class="source-table"
          :data="sources"
          :empty-text="$t('subscriptionSources.empty')"
        >
          <el-table-column
            prop="name"
            :label="$t('subscriptionSources.name')"
            min-width="105"
            show-overflow-tooltip
          />
          <el-table-column
            prop="host"
            :label="$t('subscriptionSources.host')"
            min-width="140"
            show-overflow-tooltip
          />
          <el-table-column
            prop="nodeCount"
            :label="$t('subscriptionSources.nodeCount')"
            width="78"
          />
          <el-table-column
            :label="$t('subscriptionSources.status')"
            min-width="115"
          >
            <template #default="{ row }">
              <el-tag
                :type="statusType[row.status as SubscriptionSource['status']]"
              >
                {{ $t(`subscriptionSources.${row.status}`) }}
              </el-tag>
            </template>
          </el-table-column>
          <el-table-column
            :label="$t('subscriptionSources.lastSuccessAt')"
            width="168"
          >
            <template #default="{ row }">
              {{
                row.lastSuccessAt ? timestampToDateTime(row.lastSuccessAt) : "—"
              }}
            </template>
          </el-table-column>
          <el-table-column :label="$t('common.operate')" min-width="170">
            <template #default="{ row }">
              <el-button
                link
                type="primary"
                :disabled="busy || editing"
                @click="startEditing(row)"
              >
                {{ $t("subscriptionSources.replace") }}
              </el-button>
              <el-button
                link
                type="primary"
                :disabled="busy || editing"
                @click="refresh(row)"
              >
                {{ $t("subscriptionSources.refresh") }}
              </el-button>
              <el-popconfirm
                :title="$t('subscriptionSources.deleteConfirm')"
                :disabled="busy || editing"
                @confirm="remove(row)"
              >
                <template #reference>
                  <el-button link type="danger" :disabled="busy || editing">
                    {{ $t("common.delete") }}
                  </el-button>
                </template>
              </el-popconfirm>
            </template>
          </el-table-column>
        </el-table>
      </section>

      <section class="nodes-section">
        <h3>{{ $t("subscriptionSources.allNodes") }}</h3>
        <div v-if="!loading" class="node-groups">
          <section
            v-for="group in nodeGroups"
            :key="group.id"
            class="node-group"
          >
            <header class="node-group-heading">
              <h4>{{ group.name }}</h4>
              <span v-if="group.host && group.host !== group.name">{{
                group.host
              }}</span>
            </header>
            <ul v-if="group.nodes.length" class="node-list">
              <li v-for="(node, index) in group.nodes" :key="index">
                <strong>{{ node.name }}</strong>
                <span>{{ nodeEndpoint(node) }}</span>
              </li>
            </ul>
            <p v-else class="no-nodes">
              {{ $t("subscriptionSources.noNodes") }}
            </p>
          </section>
        </div>
      </section>
    </div>
  </el-dialog>
</template>

<script setup lang="ts">
import {
  deleteSubscriptionSource,
  getSubscriptionNodeManagement,
  refreshSubscriptionSource,
  saveSubscriptionSource,
} from "@/api/account/subscriptionSources";
import type {
  SubscriptionNode,
  SubscriptionSource,
} from "@/api/account/subscriptionSources";
import { timestampToDateTime } from "@/utils/time";
import { useI18n } from "vue-i18n";

const { t } = useI18n();
const props = defineProps<{ accountId: number; accountName: string }>();
const emit = defineEmits<{ (event: "closed"): void }>();
const open = ref(true);
const loading = ref(true);
const busy = ref(false);
const editing = ref(false);
const sourceId = ref<number>();
const sources = ref<SubscriptionSource[]>([]);
const localNode = ref<SubscriptionNode | null>(null);
const nodeGroups = computed(() => [
  {
    id: "local",
    name: t("subscriptionSources.localGroup"),
    host: "",
    nodes: localNode.value ? [localNode.value] : [],
  },
  ...sources.value,
]);
const draft = reactive({ name: "", url: "" });
const statusType = {
  ready: "success",
  stale: "warning",
  unavailable: "info",
  denied: "danger",
} as const;

onMounted(async () => {
  try {
    const { data } = await getSubscriptionNodeManagement(props.accountId);
    localNode.value = data.localNode;
    sources.value = data.sources;
  } catch {
    // The shared request handler displays the error.
  } finally {
    loading.value = false;
  }
});

function nodeEndpoint(node: SubscriptionNode) {
  const host = node.server.includes(":") ? `[${node.server}]` : node.server;
  return `${host}:${node.ports || node.port}`;
}

function startEditing(source?: SubscriptionSource) {
  sourceId.value = source?.id;
  draft.name = source?.name ?? "";
  draft.url = "";
  editing.value = true;
}

function finishEditing() {
  draft.url = "";
  editing.value = false;
}

function mergeSource(source: SubscriptionSource) {
  const index = sources.value.findIndex((item) => item.id === source.id);
  if (index < 0) {
    sources.value.push(source);
  } else {
    sources.value.splice(index, 1, source);
  }
}

async function save() {
  if (busy.value || loading.value || !draft.url.trim()) return;
  busy.value = true;
  try {
    const { data } = await saveSubscriptionSource(
      props.accountId,
      sourceId.value,
      {
        name: draft.name.trim(),
        url: draft.url.trim(),
      }
    );
    mergeSource(data);
    finishEditing();
  } catch {
    // Keep the form open so the source can be corrected.
  } finally {
    busy.value = false;
  }
}

async function refresh(source: SubscriptionSource) {
  if (busy.value) return;
  busy.value = true;
  try {
    const { data } = await refreshSubscriptionSource(
      props.accountId,
      source.id
    );
    mergeSource(data);
  } catch {
    // The shared request handler displays the error.
  } finally {
    busy.value = false;
  }
}

async function remove(source: SubscriptionSource) {
  if (busy.value) return;
  busy.value = true;
  try {
    await deleteSubscriptionSource(props.accountId, source.id);
    sources.value = sources.value.filter((item) => item.id !== source.id);
  } catch {
    // The shared request handler displays the error.
  } finally {
    busy.value = false;
  }
}
</script>

<style scoped>
.node-management {
  max-height: 65vh;
  overflow-y: auto;
}

.section-heading,
.node-group-heading,
.node-list li {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 4px 12px;
}

.section-heading {
  justify-content: space-between;
  align-items: center;
}

.section-heading h3,
.nodes-section h3 {
  margin: 0;
  font-size: 16px;
  color: var(--el-text-color-primary);
}

.source-form,
.source-table {
  margin-top: 16px;
}

.nodes-section {
  margin-top: 20px;
  padding-top: 16px;
  border-top: 1px solid var(--el-border-color);
}

.node-groups {
  display: grid;
  gap: 12px;
  margin-top: 12px;
}

.node-group {
  padding: 12px;
  border: 1px solid var(--el-border-color-light);
  border-radius: 6px;
  overflow-wrap: anywhere;
}

.node-group-heading h4 {
  margin: 0;
  color: var(--el-text-color-primary);
}

.node-group-heading span,
.node-list span,
.no-nodes {
  color: var(--el-text-color-secondary);
}

.node-list,
.no-nodes {
  margin: 8px 0 0;
}

.node-list {
  list-style: none;
  padding: 0;
}

.node-list li + li {
  margin-top: 4px;
}
</style>
