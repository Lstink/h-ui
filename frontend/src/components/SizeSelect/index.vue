<script setup lang="ts">
import { useAppStore } from "@/store/modules/app";
import { useI18n } from "vue-i18n";

const appStore = useAppStore();
const { t } = useI18n();

const sizeOptions = [
  { label: "ui.sizeDefault", value: "default" },
  { label: "ui.sizeLarge", value: "large" },
  { label: "ui.sizeSmall", value: "small" },
];

function handleSizeChange(size: string) {
  appStore.changeSize(size);
  ElMessage.success(t("ui.layoutChanged"));
}
</script>

<template>
  <el-dropdown trigger="click" @command="handleSizeChange">
    <div>
      <svg-icon icon-class="size" />
    </div>
    <template #dropdown>
      <el-dropdown-menu>
        <el-dropdown-item
          v-for="item of sizeOptions"
          :key="item.value"
          :disabled="appStore.size == item.value"
          :command="item.value"
        >
          {{ $t(item.label) }}
        </el-dropdown-item>
      </el-dropdown-menu>
    </template>
  </el-dropdown>
</template>
