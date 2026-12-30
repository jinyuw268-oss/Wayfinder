// SPDX-License-Identifier: GPL-2.0-only
// Only the fixed, isolated Wayfinder IPv4 device path. No host hooks.
#include <linux/capability.h>
#include <linux/fs.h>
#include <linux/ip.h>
#include <linux/miscdevice.h>
#include <linux/module.h>
#include <linux/netfilter_ipv4.h>
#include <linux/nsproxy.h>
#include <linux/pid.h>
#include <linux/sched/task.h>
#include <linux/uaccess.h>
#include <net/net_namespace.h>

#define WF_ABI 0x57465001
#define WF_MARK 0x57465001
#define WF_CAPS 0x1ff
#define WF_LIMIT (20ULL * NSEC_PER_SEC)
enum { WF_INFO, WF_BIND, WF_GRANT, WF_RENEW, WF_REVOKE };
struct wf_msg {
	__u32 abi, op, caps, pid, nsfd, addr;
	__u64 dev, ino, birth, generation, old, until, committed, cutoff;
};
#define WF_CMD _IOWR('W', 0x36, struct wf_msg)

struct wf_gate {
	struct list_head link;
	struct mutex control;
	spinlock_t lock;
	struct net *net;
	struct task_struct *worker, *owner;
	struct nf_hook_ops ops[4];
	struct wf_msg id;
	u64 cutoff, boot_limit;
	bool retired;
};

static LIST_HEAD(gates);
static DEFINE_MUTEX(gates_lock);
static atomic64_t generation = ATOMIC64_INIT(0);

// Softirq readers must never wait for a task lock held by the interrupted
// context. Contention denies this packet but does not retire a healthy owner.
static int task_here(struct task_struct *t, struct net *net)
{
	bool ok;

	if (!spin_trylock(&t->alloc_lock))
		return -EAGAIN;
	ok = t->nsproxy && (!net || t->nsproxy->net_ns == net) &&
	     !(READ_ONCE(t->flags) & PF_EXITING) && !READ_ONCE(t->exit_state);
	task_unlock(t);
	return ok;
}

static int owners_live(struct wf_gate *g)
{
	int worker = task_here(g->worker, g->net);

	return worker == 1 ? task_here(g->owner, NULL) : worker;
}

// Ingress and egress are checked before the nft rules and again at delivery.
// The dedicated nft chains clear inherited marks first. A missing hook can
// never create the mark needed to pass those chains.
static unsigned int filter(void *priv, struct sk_buff *skb,
			   const struct nf_hook_state *s)
{
	struct wf_gate *g = priv;
	bool inbound = s->hook == NF_INET_PRE_ROUTING || s->hook == NF_INET_LOCAL_IN;
	struct iphdr hdr, *ip;
	bool live;
	int owners;

	ip = skb_header_pointer(skb, skb_network_offset(skb), sizeof(hdr), &hdr);
	if (!ip)
		return NF_DROP;
	if ((inbound ? ip->saddr : ip->daddr) != g->id.addr)
		return NF_ACCEPT;

	spin_lock_bh(&g->lock);
	owners = owners_live(g);
	live = g->cutoff && owners == 1 && ktime_get_real_ns() < g->cutoff &&
	       ktime_get_boottime_ns() < g->boot_limit;
	if (!live && g->cutoff && owners != -EAGAIN) {
		g->retired = true;
		g->cutoff = 0;
	}
	spin_unlock_bh(&g->lock);
	if (!live)
		return NF_DROP;
	if (s->hook == NF_INET_PRE_ROUTING || s->hook == NF_INET_LOCAL_OUT)
		skb->mark = WF_MARK;
	return NF_ACCEPT;
}

static int attach(struct wf_gate *g, struct wf_msg *q)
{
	static const unsigned int hooks[] = {
		NF_INET_PRE_ROUTING, NF_INET_LOCAL_OUT, NF_INET_LOCAL_IN, NF_INET_POST_ROUTING
	};
	static const int priorities[] = { -160, -10, NF_IP_PRI_LAST, NF_IP_PRI_LAST };
	struct wf_gate *other;
	struct task_struct *t;
	struct pid *pid;
	struct net *net;
	int i, err = -ESTALE;

	if (g->net || !q->pid || !q->addr || !q->ino || !q->dev ||
	    q->generation || q->birth || q->old || q->until)
		return -EINVAL;
	net = get_net_ns_by_fd(q->nsfd);
	if (IS_ERR(net))
		return -EBADF;
	if (net == &init_net || net == current->nsproxy->net_ns ||
	    net->ns.inum != q->ino)
		goto drop_net;
	pid = find_get_pid(q->pid);
	t = get_pid_task(pid, PIDTYPE_TGID);
	put_pid(pid);
	if (!t)
		goto drop_net;
	if (task_here(t, net) != 1 || !t->start_boottime)
		goto drop_task;
	mutex_lock(&gates_lock);
	list_for_each_entry(other, &gates, link) {
		if (other->net == net) {
			err = -EBUSY;
			goto unlock;
		}
	}
	g->worker = t;
	g->net = net;
	q->birth = t->start_boottime;
	q->generation = atomic64_inc_return(&generation);
	g->id = *q;
	for (i = 0; i < ARRAY_SIZE(hooks); ++i) {
		g->ops[i].pf = NFPROTO_IPV4;
		g->ops[i].hook = filter;
		g->ops[i].hooknum = hooks[i];
		g->ops[i].priority = priorities[i];
		g->ops[i].priv = g;
	}
	err = nf_register_net_hooks(net, g->ops, ARRAY_SIZE(g->ops));
	if (!err) {
		list_add(&g->link, &gates);
		mutex_unlock(&gates_lock);
		return 0;
	}
	synchronize_net();
	g->net = NULL;
	g->worker = NULL;
unlock:
	mutex_unlock(&gates_lock);
drop_task:
	put_task_struct(t);
drop_net:
	put_net(net);
	return err;
}

static int update(struct wf_gate *g, struct wf_msg *q)
{
	u64 boot, now;
	int err = -ESTALE;

	if (!g->net || q->ino != g->id.ino || q->dev != g->id.dev ||
	    q->birth != g->id.birth || q->generation != g->id.generation ||
	    q->pid || q->nsfd || q->addr)
		return -ESTALE;
	spin_lock_bh(&g->lock);
	if (q->op == WF_REVOKE) {
		g->retired = true;
		g->cutoff = 0;
		q->committed = ktime_get_real_ns();
		err = 0;
		goto out;
	}
	if (g->retired || owners_live(g) != 1)
		goto out;
	boot = ktime_get_boottime_ns();
	now = ktime_get_real_ns();
	if (q->op == WF_GRANT) {
		if (q->old || g->cutoff)
			goto out;
	} else if (q->op != WF_RENEW || q->old != g->cutoff ||
		   q->old <= now || g->boot_limit <= boot || q->old == q->until) {
		goto out;
	}
	if (q->until <= now || q->until - now > WF_LIMIT) {
		err = -ERANGE;
		goto out;
	}
	g->boot_limit = boot + (q->until - now);
	g->cutoff = q->until;
	q->committed = now;
	q->cutoff = g->cutoff;
	err = 0;
out:
	spin_unlock_bh(&g->lock);
	if (!err && q->op == WF_REVOKE)
		synchronize_net();
	return err;
}

static long control(struct file *file, unsigned int cmd, unsigned long arg)
{
	struct wf_gate *g = file->private_data;
	struct wf_msg q;
	void __user *ptr = (void __user *)arg;
	int err;

	if (cmd != WF_CMD || !capable(CAP_NET_ADMIN) || g->owner != current->group_leader)
		return -EPERM;
	if (copy_from_user(&q, ptr, sizeof(q)))
		return -EFAULT;
	if (q.abi != WF_ABI || q.caps || q.committed || q.cutoff || q.op > WF_REVOKE)
		return -EINVAL;
	mutex_lock(&g->control);
	if (q.op == WF_INFO)
		err = 0;
	else if (q.op == WF_BIND)
		err = attach(g, &q);
	else
		err = update(g, &q);
	q.caps = WF_CAPS;
	if (!err && copy_to_user(ptr, &q, sizeof(q))) {
		spin_lock_bh(&g->lock);
		g->retired = true;
		g->cutoff = 0;
		spin_unlock_bh(&g->lock);
		err = -EFAULT;
	}
	mutex_unlock(&g->control);
	return err;
}

static int acquire(struct inode *inode, struct file *file)
{
	struct wf_gate *g;

	if (!capable(CAP_NET_ADMIN))
		return -EPERM;
	g = kzalloc(sizeof(*g), GFP_KERNEL);
	if (!g)
		return -ENOMEM;
	mutex_init(&g->control);
	spin_lock_init(&g->lock);
	g->owner = current->group_leader;
	get_task_struct(g->owner);
	file->private_data = g;
	return 0;
}

static int detach(struct inode *inode, struct file *file)
{
	struct wf_gate *g = file->private_data;

	if (g->net) {
		spin_lock_bh(&g->lock);
		g->cutoff = 0;
		g->retired = true;
		spin_unlock_bh(&g->lock);
		mutex_lock(&gates_lock);
		nf_unregister_net_hooks(g->net, g->ops, ARRAY_SIZE(g->ops));
		synchronize_net();
		list_del(&g->link);
		mutex_unlock(&gates_lock);
		put_task_struct(g->worker);
		put_net(g->net);
	}
	put_task_struct(g->owner);
	kfree(g);
	return 0;
}

static const struct file_operations wf_ops = {
	.owner = THIS_MODULE, .open = acquire, .unlocked_ioctl = control,
	.release = detach, .llseek = noop_llseek,
};
static struct miscdevice wf_dev = {
	.minor = MISC_DYNAMIC_MINOR, .name = "wayfinder-pair",
	.mode = 0600, .fops = &wf_ops,
};
module_misc_device(wf_dev);
MODULE_LICENSE("GPL");
MODULE_DESCRIPTION("Wayfinder dedicated namespace lease gate");
