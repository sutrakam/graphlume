defmodule Blog do
  import Ecto.Query
  alias Blog.{Comment, Repo}

  def list_comments(article) do
    Repo.all(from(c in Comment, where: c.article_id == ^article.id))
  end

  def get_comment!(id), do: Repo.get!(Comment, id)

  def create_comment(attrs) do
    %Comment{}
    |> Comment.changeset(attrs)
    |> Repo.insert()
  end
end
