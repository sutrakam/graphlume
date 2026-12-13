defmodule MyApp.Accounts.User do
  use MyApp.Schema
  import MyApp.Query

  schema "users" do
    field :email, :string
  end

  def active(repo) do
    repo.all(from(u in "users", where: u.active == true, select: u.id))
  end

  def by_email(email) do
    from u in User, where: u.email == ^email
  end

  def purge(repo) do
    repo.delete_all("sessions")
    Repo.insert_all("audit_log", [%{event: "purge"}])
  end
end
