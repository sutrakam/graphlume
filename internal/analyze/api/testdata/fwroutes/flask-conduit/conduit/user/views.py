from flask import Blueprint
from flask_jwt_extended import jwt_required

blueprint = Blueprint('user', __name__)


@blueprint.route('/api/users', methods=('POST',))
@use_kwargs(user_schema)
def register_user(username, email, password, **kwargs):
    pass


@blueprint.route('/api/users/login', methods=('POST',))
@jwt_optional
def login_user(email, password, **kwargs):
    pass


@blueprint.route('/api/user', methods=('GET',))
@jwt_required
def get_user():
    pass


@blueprint.route(
    '/api/user',
    methods={'PUT', 'PATCH'},
)
@jwt_required
def update_user(**kwargs):
    pass


@blueprint.route('/api/articles/<slug>/comments/<cid>', methods=['DELETE'])
def delete_comment_on_article(slug, cid):
    pass
