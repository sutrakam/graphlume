package models

const TableNameUser = "corp_users"

func (Company) TableName() string { return "corp_companies" }

func (*User) TableName() string { return TableNameUser }
