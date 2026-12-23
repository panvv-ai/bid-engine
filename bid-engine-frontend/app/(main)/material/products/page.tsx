"use client";

import MaterialTypeListPage from "@/components/material/type-list-page";
import {
  useProductList,
  useProductAdd,
  useProductUpdate,
  useProductDelete,
} from "@/service/material";

export default function ProductsPage() {
  const { fetchList, listLoading } = useProductList();
  const { fetchAdd, addLoading } = useProductAdd();
  const { fetchUpdate, updateLoading } = useProductUpdate();
  const { fetchDelete, deleteLoading } = useProductDelete();

  return (
    <MaterialTypeListPage
      type="product"
      typeName="产品与知产"
      addButtonLabel="新增产品 / 知产"
      fileAccept=".jpg,.jpeg,.png,.pdf,.doc,.docx"
      uploadHint="支持上传软著/专利证书、CMA/CNAS 检测报告、原厂授权函、产品彩页（JPG/PNG ≤5MB，PDF/DOC/DOCX ≤200MB）"
      descPlaceholder="例：标擎智慧水务物联网平台 V3.5，具备软件著作权及 CMA 第三方检测报告，支持百万级终端并发接入"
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
