import { Kysely, PostgresDialect } from './db-types';

export async function migrate(db: Kysely<any>) {
  await db.schema.createTable('person').addColumn('id', 'serial').execute();
  await db.schema.alterTable('person').addColumn('age', 'integer').execute();
  await db.schema.dropTable('pet').execute();
}

export async function run(db: Kysely<any>, name: string) {
  await db.selectFrom('person').selectAll().execute();
  await db.insertInto('person').values({ name }).execute();
  await db.updateTable('person as p').set({ name }).execute();
  await db.deleteFrom('pet').where('id', '=', 1).execute();
  await db.selectFrom(name).selectAll().execute();
}
