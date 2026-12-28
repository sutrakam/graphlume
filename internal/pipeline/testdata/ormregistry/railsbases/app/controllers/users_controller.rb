class UsersController < ApplicationController
  def index
    @users = User.where(active: true)
  end

  def admins
    @admins = Admin.where(active: true)
  end

  def totals
    @totals = OrderTotal.where(active: true)
  end
end
