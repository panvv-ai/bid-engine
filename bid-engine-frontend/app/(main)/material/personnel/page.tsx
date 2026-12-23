"use client";

import MaterialTypeListPage from "@/components/material/type-list-page";
import {
  usePersonnelList,
  usePersonnelAdd,
  usePersonnelUpdate,
  usePersonnelDelete,
} from "@/service/material";

export default function PersonnelListPage() {
  const { fetchList, listLoading } = usePersonnelList();
  const { fetchAdd, addLoading } = usePersonnelAdd();
  const { fetchUpdate, updateLoading } = usePersonnelUpdate();
  const { fetchDelete, deleteLoading } = usePersonnelDelete();

  return (
    <MaterialTypeListPage
      type="personnel"
      typeName="核心人员"
      addButtonLabel="新增核心人员"
      fileAccept=".jpg,.jpeg,.png,.pdf,.doc,.docx"
      uploadHint="支持上传简历、职称/执业资格证、社保证明（JPG/PNG ≤5MB，PDF/DOC/DOCX ≤200MB）"
      descPlaceholder="例：12 年政务与智慧水务项目管理经验，持有高项/一级建造师证书，近 3 年主导 5 个千万级项目交付"
      fetchList={fetchList}
      listLoading={listLoading}
      fetchAdd={fetchAdd}
      addLoading={addLoading}
      fetchUpdate={fetchUpdate}
      updateLoading={updateLoading}
      fetchDelete={fetchDelete}
      deleteLoading={deleteLoading}
    />
  );
}
