package model

import (
	"time"
)

const TableNameMaterialAsset = "material_asset"

// MaterialAsset 标擎统一企业/个人投标资产主表（支持五大资产类型，全局唯一主键）
type MaterialAsset struct {
	ID             int64      `gorm:"column:id;primaryKey;autoIncrement:true" json:"id"`
	UserID         int64      `gorm:"column:user_id;not null;default:0" json:"user_id"`
	CompanyID      int32      `gorm:"column:company_id;not null;default:0" json:"company_id"`
	AssetType      string     `gorm:"column:asset_type;not null" json:"asset_type"`
	SubType        string     `gorm:"column:sub_type;not null;default:''" json:"sub_type"`
	Name           string     `gorm:"column:name;not null" json:"name"`
	Description    string     `gorm:"column:description" json:"description"`
	TagsJSON       string     `gorm:"column:tags_json" json:"tags_json"`
	AttrsJSON      string     `gorm:"column:attrs_json" json:"attrs_json"`
	ValidFrom      *time.Time `gorm:"column:valid_from" json:"valid_from"`
	ValidTo        *time.Time `gorm:"column:valid_to" json:"valid_to"`
	ContractAmount *float64   `gorm:"column:contract_amount" json:"contract_amount"`
	ProjectDate    *time.Time `gorm:"column:project_date" json:"project_date"`
	OcrStatus      string     `gorm:"column:ocr_status;not null;default:pending" json:"ocr_status"`
	IndexStatus    string     `gorm:"column:index_status;not null;default:pending" json:"index_status"`
	IndexedAt      *time.Time `gorm:"column:indexed_at" json:"indexed_at"`
	LastError      string     `gorm:"column:last_error" json:"last_error"`
	Status         int8       `gorm:"column:status;not null;default:1" json:"status"`
	LegacyType     string     `gorm:"column:legacy_type;not null;default:''" json:"legacy_type"`
	LegacyID       int64      `gorm:"column:legacy_id;not null;default:0" json:"legacy_id"`
	CreatedAt      time.Time  `gorm:"column:created_at;default:CURRENT_TIMESTAMP" json:"created_at"`
	UpdatedAt      time.Time  `gorm:"column:updated_at;default:CURRENT_TIMESTAMP" json:"updated_at"`
}

func (*MaterialAsset) TableName() string {
	return TableNameMaterialAsset
}
