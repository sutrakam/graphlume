package db

import "testing"

// A Phoenix context's Repo calls and queries on a schema declared in another
// file are staged by the schema's full module name, through the alias it is
// spelled with, whichever form the call takes and the pipeline it comes
// from.
func TestORMEctoSchemaOfAnotherFile(t *testing.T) {
	src := `defmodule RealWorld.Blog do
  import Ecto.Query, warn: false
  alias RealWorld.Repo
  alias RealWorld.Blog.{Article, Comment}

  def list_comments(article) do
    Repo.all(from(c in Comment, where: c.article_id == ^article.id))
  end

  def get_article_by_slug!(slug), do: Repo.get_by!(Article, slug: slug)

  def find(slug) do
    Article
    |> where(slug: ^slug)
    |> Repo.one()
  end

  def create_comment(attrs \\ %{}) do
    %Comment{}
    |> Comment.changeset(attrs)
    |> Repo.insert()
  end
end
`
	checkSummary(t, "lib/real_world/blog/blog.ex", src, []string{
		"7 ecto.from READ @entity:?:realworld.blog.comment certain",
		"10 ecto.get_by READ @entity:?:realworld.blog.article certain",
		"15 ecto.one READ @entity:?:realworld.blog.article certain",
		"21 ecto.insert WRITE @entity:?:realworld.blog.comment certain",
	})
}
