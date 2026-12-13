use sea_orm::entity::prelude::*;

#[derive(Clone, Debug, PartialEq, DeriveEntityModel)]
#[sea_orm(table_name = "cake")]
pub struct Model {
    #[sea_orm(primary_key)]
    pub id: i32,
    pub name: String,
}

pub async fn list(db: &DatabaseConnection) -> Vec<Model> {
    Entity::find().all(db).await.unwrap()
}

pub async fn remove(db: &DatabaseConnection, id: i32) {
    Entity::delete_by_id(id).exec(db).await.unwrap();
}
