const knex = require('./cache')({ client: 'pg' });

async function setup() {
  await knex.schema.createTable('accounts', (t) => {
    t.increments('id');
  });
  await knex.schema.dropTableIfExists('legacy_accounts');
}

async function run(id, table) {
  const row = await knex('accounts').where({ id }).first();
  await knex('accounts').insert({ id });
  await knex('ledger as l').update({ seen: true });
  await knex('sessions').where({ id }).del();
  await knex.select('id').from('audit_log');
  await knex.insert({ id }).into('audit_log');
  await knex(table).insert({ id });
  return row;
}
