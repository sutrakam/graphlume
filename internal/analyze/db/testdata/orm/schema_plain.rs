use crate::query::prelude::*;

table! {
    users (id) {
        id -> Int4,
        name -> Varchar,
    }
}

table! {
    #[sql_name = "blog_posts"]
    posts (id) {
        id -> Int4,
    }
}

pub fn create(conn: &mut PgConnection, name: &str) {
    insert_into(users::table).values(name).execute(conn);
    let rows = users::table.filter(users::name.eq(name)).load::<User>(conn);
    update(posts::table).set(posts::id.eq(1)).execute(conn);
    delete(users::table.filter(users::id.eq(1))).execute(conn);
    let n = comments::table.count().get_result::<i64>(conn);
}
